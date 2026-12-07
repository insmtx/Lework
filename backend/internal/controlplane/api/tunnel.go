package api

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/ygpkg/yg-go/logs"

	"github.com/insmtx/lework/backend/internal/controlplane/event"
	"github.com/insmtx/lework/backend/pkg/messaging"
)

const (
	// tunnelBridgeBuffer bounds one browser bridge. Tunnel bytes are lossy:
	// a full buffer drops frames and the seq check tears the bridge down
	// instead of delivering corrupted data.
	tunnelBridgeBuffer = 1024

	// tunnelChunkLimit is the largest browser-to-agent chunk and the largest
	// agent event accepted. It mirrors the agent-side limit.
	tunnelChunkLimit = 32 << 10

	// tunnelPerNodeLimit is a per-instance abuse guard, not a cluster quota.
	tunnelPerNodeLimit = 16

	// tunnelWriteTimeout bounds one browser-to-agent chunk.
	tunnelWriteTimeout = 10 * time.Second

	// tunnelBrowserTimeout bounds one browser write; a tab that stops reading
	// is disconnected instead of blocking shutdown.
	tunnelBrowserTimeout = 10 * time.Second
)

// tunnelOpenParams is the agent request shape for tunnel.open.
type tunnelOpenParams struct {
	TunnelID string `json:"tunnel_id"`
	Port     int    `json:"port"`
}

// tunnelWriteParams is the agent request shape for tunnel.write.
type tunnelWriteParams struct {
	TunnelID string `json:"tunnel_id"`
	Data     string `json:"data"`
}

// tunnelIDParams is shared by tunnel.close.
type tunnelIDParams struct {
	TunnelID string `json:"tunnel_id"`
}

// tunnelEventPayload is the agent event payload for tunnel.data/close.
type tunnelEventPayload struct {
	TunnelID string `json:"tunnel_id"`
	Seq      int64  `json:"seq"`
	Data     string `json:"data"`
}

// tunnelErrorFrame is the text frame a desktop client can surface in a dialog.
type tunnelErrorFrame struct {
	Type    string `json:"type"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

// handleTunnelWebSocket bridges one browser TCP connection to a loopback port
// on the node. The desktop main process listens on the original port, so the
// browser keeps its URL, cookies and WebSocket upgrades unchanged.
func (a *API) handleTunnelWebSocket(w http.ResponseWriter, r *http.Request) {
	port, err := strconv.Atoi(r.PathValue("port"))
	if err != nil || port < 1 || port > 65535 {
		writeAPIError(w, http.StatusBadRequest, "invalid_port", "port must be between 1 and 65535")
		return
	}

	nodeID := r.PathValue("id")
	if !a.requireNode(w, r, nodeID) {
		return
	}
	nodeID, ok := a.nodeWithCapabilities(w, r, "tunnel.open")
	if !ok {
		return
	}
	if !a.acquireTunnel(nodeID) {
		writeAPIError(w, http.StatusServiceUnavailable, "tunnel_limit", "too many preview tunnels for this node")
		return
	}
	defer a.releaseTunnel(nodeID)

	tunnelID, err := newTunnelID()
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "internal error")
		return
	}

	upgrader := websocket.Upgrader{
		HandshakeTimeout: 10 * time.Second,
		ReadBufferSize:   tunnelChunkLimit,
		WriteBufferSize:  tunnelChunkLimit,
		CheckOrigin:      sameOriginOrEmpty,
	}
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()
	// A browser may send a larger TCP chunk than one agent frame; allow it and
	// split below instead of closing a healthy page.
	conn.SetReadLimit(1 << 20)
	socket := &browserSocket{conn: conn}

	// Subscribe before open so bytes produced during the handshake are not lost.
	events, unsubscribe := a.subscribeTunnel(r.Context(), nodeID, tunnelID)
	defer unsubscribe()
	hubEvents, cancelHub := a.hub.Subscribe(64)
	defer cancelHub()

	openCtx, cancelOpen := context.WithTimeout(r.Context(), a.requestTimeout)
	_, openErr := a.callAgent(openCtx, nodeID, "tunnel.open", tunnelOpenParams{
		TunnelID: tunnelID,
		Port:     port,
	})
	cancelOpen()
	if openErr != nil {
		_ = socket.writeText(tunnelErrorFrame{
			Type:    "error",
			Code:    "tunnel_unavailable",
			Message: "node service is unavailable",
		})
		a.closeTunnel(nodeID, tunnelID)
		return
	}

	bridgeCtx, cancel := context.WithCancel(r.Context())
	defer cancel()

	errCh := make(chan error, 2)
	go func() {
		errCh <- a.tunnelEventWriter(bridgeCtx, socket, events, hubEvents, nodeID, tunnelID)
	}()
	go func() {
		errCh <- a.tunnelInputReader(bridgeCtx, socket, nodeID, tunnelID)
	}()

	// The first side to finish owns shutdown: cancel the other goroutine, close
	// the socket to unblock its read, then close the remote tunnel with a fresh
	// context because r.Context is already canceled on a browser disconnect.
	err = <-errCh
	cancel()
	_ = conn.Close()
	a.closeTunnel(nodeID, tunnelID)

	select {
	case <-errCh:
	case <-time.After(time.Second):
	}
	if err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, websocket.ErrCloseSent) {
		// The observing side already reported to the browser; no internal
		// detail is copied to the page.
		return
	}
}

// acquireTunnel reserves one per-node slot for this API instance.
func (a *API) acquireTunnel(nodeID string) bool {
	a.tunnelMu.Lock()
	defer a.tunnelMu.Unlock()
	if a.tunnelActive == nil {
		a.tunnelActive = make(map[string]int)
	}
	if a.tunnelActive[nodeID] >= tunnelPerNodeLimit {
		return false
	}
	a.tunnelActive[nodeID]++
	return true
}

// releaseTunnel returns one slot; deleting the key keeps the map bounded.
func (a *API) releaseTunnel(nodeID string) {
	a.tunnelMu.Lock()
	defer a.tunnelMu.Unlock()
	if a.tunnelActive[nodeID] <= 1 {
		delete(a.tunnelActive, nodeID)
		return
	}
	a.tunnelActive[nodeID]--
}

// subscribeTunnel starts a cluster-bus subscription for one node/tunnel pair.
//
// The returned channel is buffered like the PTY one: a full buffer drops the
// newest event, and the resulting seq gap closes the bridge.
func (a *API) subscribeTunnel(ctx context.Context, nodeID, tunnelID string) (<-chan event.Event, func()) {
	events := make(chan event.Event, tunnelBridgeBuffer)

	subject, err := messaging.ControlPlaneTunnelSubject(nodeID, tunnelID)
	if err != nil {
		logs.Warnf("controlplane: tunnel subscribe for node %s tunnel %s: %v", nodeID, tunnelID, err)
		return events, func() {}
	}
	if a.coreSub == nil {
		logs.Warnf("controlplane: tunnel subscribe for node %s tunnel %s: core subscriber is not configured",
			nodeID, tunnelID)
		return events, func() {}
	}

	child, cancel := context.WithCancel(ctx)
	var once sync.Once
	unsubscribe := func() {
		once.Do(cancel)
	}

	go func() {
		_ = a.coreSub.SubscribeCore(child, subject, "",
			func(_ context.Context, payload []byte) []byte {
				var ev event.Event
				if err := json.Unmarshal(payload, &ev); err != nil {
					// Malformed bus payloads are dropped; one bad frame must not
					// tear down a working page.
					return nil
				}
				select {
				case events <- ev:
				default:
					// Slow browser: drop the frame and let the seq gap fail loud.
				}
				return nil
			})
	}()

	return events, unsubscribe
}

// closeTunnel asks the agent to release one TCP connection; it is idempotent.
func (a *API) closeTunnel(nodeID, tunnelID string) {
	if nodeID == "" || tunnelID == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, _ = a.callAgent(ctx, nodeID, "tunnel.close", tunnelIDParams{TunnelID: tunnelID})
}

// tunnelInputReader forwards browser binary frames as ordered agent writes.
func (a *API) tunnelInputReader(
	ctx context.Context,
	socket *browserSocket,
	nodeID, tunnelID string,
) error {
	for {
		messageType, data, err := socket.conn.ReadMessage()
		if err != nil {
			return err
		}
		if messageType != websocket.BinaryMessage {
			continue
		}
		for start := 0; start < len(data); start += tunnelChunkLimit {
			end := start + tunnelChunkLimit
			if end > len(data) {
				end = len(data)
			}
			writeCtx, cancel := context.WithTimeout(ctx, tunnelWriteTimeout)
			_, err := a.callAgent(writeCtx, nodeID, "tunnel.write", tunnelWriteParams{
				TunnelID: tunnelID,
				Data:     base64.StdEncoding.EncodeToString(data[start:end]),
			})
			cancel()
			if err != nil {
				return err
			}
		}
	}
}

// tunnelEventWriter forwards agent bytes to the browser and closes the bridge
// on a seq gap or node disconnect instead of delivering corrupted data.
func (a *API) tunnelEventWriter(
	ctx context.Context,
	socket *browserSocket,
	events <-chan event.Event,
	hubEvents <-chan event.Event,
	nodeID, tunnelID string,
) error {
	var lastSeq int64
	hub := hubEvents
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case ev, ok := <-hub:
			if !ok {
				// The hub drops slow subscribers; losing it must not kill the
				// tunnel silently, but there is nothing left to watch.
				hub = nil
				continue
			}
			if ev.Type == "node.offline" && ev.NodeID == nodeID {
				return errors.New("node went offline")
			}
		case ev, ok := <-events:
			if !ok {
				return errors.New("tunnel event stream closed")
			}
			if ev.NodeID != nodeID {
				continue
			}
			if ev.Type != event.EventTypeTunnelData && ev.Type != event.EventTypeTunnelClose {
				continue
			}
			var payload tunnelEventPayload
			if err := json.Unmarshal(ev.Data, &payload); err != nil {
				continue
			}
			if payload.TunnelID != tunnelID {
				continue
			}
			if ev.Type == event.EventTypeTunnelClose {
				return nil
			}
			if payload.Seq != lastSeq+1 {
				return fmt.Errorf("tunnel stream lost: got seq %d after %d", payload.Seq, lastSeq)
			}
			data, err := base64.StdEncoding.DecodeString(payload.Data)
			if err != nil {
				return fmt.Errorf("decode tunnel data: %w", err)
			}
			if len(data) > tunnelChunkLimit {
				return fmt.Errorf("tunnel chunk of %d bytes exceeds %d", len(data), tunnelChunkLimit)
			}
			if err := socket.writeBinary(data); err != nil {
				return err
			}
			lastSeq = payload.Seq
		}
	}
}

// newTunnelID returns an unguessable id so one browser cannot subscribe to
// another connection's subject.
func newTunnelID() (string, error) {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", fmt.Errorf("generate tunnel id: %w", err)
	}
	return hex.EncodeToString(buf[:]), nil
}
