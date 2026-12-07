package handler

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strconv"
	"sync"
	"time"

	"github.com/insmtx/lework/backend/internal/agentd/protocol"
)

const (
	// tunnelChunk bounds one read/write unit so it stays far below the agent
	// frame limit and one oversized page cannot produce an oversized frame.
	tunnelChunk = 32 << 10

	// tunnelDialTimeout bounds the loopback connect handshake.
	tunnelDialTimeout = 5 * time.Second

	// tunnelWriteTimeout bounds one browser-to-node write; a stalled dev server
	// must not hold the serial runner forever.
	tunnelWriteTimeout = 10 * time.Second

	// tunnelEventBuffer bounds queued node output between the read loop and the
	// runner's frame writer.
	tunnelEventBuffer = 256
)

// tunnelOpenParams is the request shape for tunnel.open.
type tunnelOpenParams struct {
	TunnelID string `json:"tunnel_id"`
	Port     int    `json:"port"`
}

// tunnelWriteParams is the request shape for tunnel.write. Data is base64 so
// the JSON protocol stays text-only.
type tunnelWriteParams struct {
	TunnelID string `json:"tunnel_id"`
	Data     string `json:"data"`
}

// tunnelIDParams is shared by tunnel.close.
type tunnelIDParams struct {
	TunnelID string `json:"tunnel_id"`
}

// tunnelOpenResult acknowledges a successful connect.
type tunnelOpenResult struct {
	Opened bool `json:"opened"`
}

// tunnelPayload is the event payload for tunnel.data / tunnel.close.
type tunnelPayload struct {
	TunnelID string `json:"tunnel_id"`
	Seq      int64  `json:"seq,omitempty"`
	Data     string `json:"data,omitempty"`
}

// tunnelManager owns the preview TCP connections for one agent process.
//
// It lives in the handler like ptyManager so a control-plane reconnect does not
// drop pages that are still open; the runner closes everything when the
// connection ends.
type tunnelManager struct {
	mu     sync.Mutex
	conns  map[string]*tunnelConn
	events chan protocol.Event
}

// tunnelConn is one loopback TCP connection keyed by the control-plane id.
type tunnelConn struct {
	id   string
	conn net.Conn
	done chan struct{}
	once sync.Once
}

func newTunnelManager(events chan protocol.Event) *tunnelManager {
	if events == nil {
		events = make(chan protocol.Event, tunnelEventBuffer)
	}
	return &tunnelManager{
		conns:  make(map[string]*tunnelConn),
		events: events,
	}
}

// open connects to a loopback port. Only 127.0.0.1 and ::1 are reachable so a
// buggy or malicious caller cannot turn the agent into a general TCP proxy.
func (m *tunnelManager) open(tunnelID string, port int) error {
	if tunnelID == "" || len(tunnelID) > 64 {
		return errors.New("tunnel.open: tunnel_id is required and must be at most 64 characters")
	}
	if port < 1 || port > 65535 {
		return fmt.Errorf("tunnel.open: port %d is out of range", port)
	}

	m.mu.Lock()
	_, exists := m.conns[tunnelID]
	m.mu.Unlock()
	if exists {
		return fmt.Errorf("tunnel.open: tunnel %q is already open", tunnelID)
	}

	conn, err := dialLoopback(port)
	if err != nil {
		return fmt.Errorf("tunnel.open: no service on port %d: %w", port, err)
	}

	t := &tunnelConn{id: tunnelID, conn: conn, done: make(chan struct{})}
	m.mu.Lock()
	if _, exists := m.conns[tunnelID]; exists {
		m.mu.Unlock()
		t.close()
		return fmt.Errorf("tunnel.open: tunnel %q is already open", tunnelID)
	}
	m.conns[tunnelID] = t
	m.mu.Unlock()

	go t.readLoop(m)
	return nil
}

// write sends one chunk and waits until the kernel accepted it. The runner is
// serial, so this per-chunk handshake is what provides write ordering.
func (m *tunnelManager) write(tunnelID string, data []byte) error {
	if len(data) > tunnelChunk {
		return fmt.Errorf("tunnel.write: chunk of %d bytes exceeds %d", len(data), tunnelChunk)
	}
	t := m.get(tunnelID)
	if t == nil {
		return fmt.Errorf("tunnel.write: tunnel %q is not open", tunnelID)
	}

	_ = t.conn.SetWriteDeadline(time.Now().Add(tunnelWriteTimeout))
	for len(data) > 0 {
		n, err := t.conn.Write(data)
		if err != nil {
			m.remove(tunnelID)
			t.close()
			return fmt.Errorf("tunnel.write: %w", err)
		}
		data = data[n:]
	}
	return nil
}

// close closes one tunnel and is idempotent.
func (m *tunnelManager) close(tunnelID string) error {
	if t := m.remove(tunnelID); t != nil {
		t.close()
	}
	return nil
}

// closeAll tears down every tunnel when the control-plane connection ends.
func (m *tunnelManager) closeAll() {
	m.mu.Lock()
	conns := make([]*tunnelConn, 0, len(m.conns))
	for id, t := range m.conns {
		conns = append(conns, t)
		delete(m.conns, id)
	}
	m.mu.Unlock()
	for _, t := range conns {
		t.close()
	}
}

func (m *tunnelManager) get(tunnelID string) *tunnelConn {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.conns[tunnelID]
}

func (m *tunnelManager) remove(tunnelID string) *tunnelConn {
	m.mu.Lock()
	defer m.mu.Unlock()
	t := m.conns[tunnelID]
	delete(m.conns, tunnelID)
	return t
}

// readLoop pumps node output into the shared event stream. A remote close still
// publishes tunnel.close so the browser connection ends instead of hanging.
func (t *tunnelConn) readLoop(m *tunnelManager) {
	var seq int64
	buf := make([]byte, tunnelChunk)
	for {
		n, err := t.conn.Read(buf)
		if n > 0 {
			seq++
			event, emitErr := tunnelEvent("tunnel.data", t.id, seq, buf[:n])
			if emitErr != nil || !t.emit(m, event) {
				return
			}
		}
		if err != nil {
			m.remove(t.id)
			event, emitErr := tunnelEvent("tunnel.close", t.id, 0, nil)
			if emitErr == nil {
				t.emit(m, event)
			}
			t.close()
			return
		}
	}
}

// emit delivers one event or aborts when the manager closed the tunnel.
func (t *tunnelConn) emit(m *tunnelManager, event protocol.Event) bool {
	select {
	case m.events <- event:
		return true
	case <-t.done:
		return false
	}
}

func (t *tunnelConn) close() {
	t.once.Do(func() {
		close(t.done)
		_ = t.conn.Close()
	})
}

// tunnelEvent builds one protocol event; seq and data are omitted for close.
func tunnelEvent(eventType, tunnelID string, seq int64, data []byte) (protocol.Event, error) {
	payload := tunnelPayload{TunnelID: tunnelID, Seq: seq}
	if len(data) > 0 {
		payload.Data = base64.StdEncoding.EncodeToString(data)
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return protocol.Event{}, fmt.Errorf("marshal %s: %w", eventType, err)
	}
	return protocol.Event{Type: eventType, Data: raw, Time: time.Now().UTC()}, nil
}

// dialLoopback tries IPv4 then IPv6 loopback; the port is already validated.
func dialLoopback(port int) (net.Conn, error) {
	portText := strconv.Itoa(port)
	var lastErr error
	for _, host := range []string{"127.0.0.1", "::1"} {
		conn, err := net.DialTimeout("tcp", net.JoinHostPort(host, portText), tunnelDialTimeout)
		if err == nil {
			return conn, nil
		}
		lastErr = err
	}
	return nil, lastErr
}

// openTunnel is the tunnel.open handler.
func (h *Handler) openTunnel(params json.RawMessage) (any, error) {
	var p tunnelOpenParams
	if err := decodeParams("tunnel.open", params, &p); err != nil {
		return nil, err
	}
	if err := h.tunnels.open(p.TunnelID, p.Port); err != nil {
		return nil, err
	}
	return tunnelOpenResult{Opened: true}, nil
}

// writeTunnel is the tunnel.write handler.
func (h *Handler) writeTunnel(params json.RawMessage) (any, error) {
	var p tunnelWriteParams
	if err := decodeParams("tunnel.write", params, &p); err != nil {
		return nil, err
	}
	if p.TunnelID == "" {
		return nil, errors.New("tunnel.write: tunnel_id is required")
	}
	data, err := base64.StdEncoding.DecodeString(p.Data)
	if err != nil {
		return nil, fmt.Errorf("tunnel.write: decode data: %w", err)
	}
	if len(data) > tunnelChunk {
		return nil, fmt.Errorf("tunnel.write: chunk of %d bytes exceeds %d", len(data), tunnelChunk)
	}
	if err := h.tunnels.write(p.TunnelID, data); err != nil {
		return nil, err
	}
	return nil, nil
}

// closeTunnel is the tunnel.close handler; closing an unknown tunnel is a no-op.
func (h *Handler) closeTunnel(params json.RawMessage) (any, error) {
	var p tunnelIDParams
	if err := decodeParams("tunnel.close", params, &p); err != nil {
		return nil, err
	}
	if p.TunnelID == "" {
		return nil, errors.New("tunnel.close: tunnel_id is required")
	}
	return nil, h.tunnels.close(p.TunnelID)
}
