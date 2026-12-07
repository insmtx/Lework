package api

import (
	"encoding/base64"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/insmtx/lework/backend/internal/agentd/protocol"
	"github.com/insmtx/lework/backend/internal/controlplane/event"
	"github.com/insmtx/lework/backend/pkg/messaging"
)

// startTunnelAgent auto-acknowledges every request and exposes the request
// stream so tests can read the generated tunnel id.
func startTunnelAgent(t *testing.T, env *testEnv) (string, *fakeAgent, <-chan protocol.Frame, func()) {
	t.Helper()
	rec, agent, conn := env.addNodeWithCapabilities("node-tunnel", []string{"tunnel.open"})
	frames, stop := startPTYAgentResponses(t, agent, conn)
	return rec.ID, agent, frames, stop
}

func dialTunnel(t *testing.T, env *testEnv, nodeID string, port string) (*websocket.Conn, *httptest.Server) {
	t.Helper()
	srv := httptest.NewServer(env.mux)
	t.Cleanup(srv.Close)

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") +
		"/api/nodes/" + nodeID + "/tunnel/" + port + "/ws"
	ws, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("dial tunnel websocket: %v", err)
	}
	t.Cleanup(func() { _ = ws.Close() })
	return ws, srv
}

func awaitForwarded(t *testing.T, frames <-chan protocol.Frame, method string) protocol.Frame {
	t.Helper()
	deadline := time.After(2 * time.Second)
	for {
		select {
		case frame := <-frames:
			if frame.Method == method {
				return frame
			}
		case <-deadline:
			t.Fatalf("timed out waiting for forwarded %s", method)
			return protocol.Frame{}
		}
	}
}

func publishTunnelEvent(t *testing.T, env *testEnv, nodeID, tunnelID, eventType, payload string) {
	t.Helper()
	subject, err := messaging.ControlPlaneTunnelSubject(nodeID, tunnelID)
	if err != nil {
		t.Fatalf("tunnel subject: %v", err)
	}
	raw, err := json.Marshal(event.Event{
		NodeID: nodeID,
		Type:   eventType,
		Data:   json.RawMessage(payload),
		Time:   time.Now(),
	})
	if err != nil {
		t.Fatalf("marshal tunnel event: %v", err)
	}
	if delivered := env.core.publish(subject, raw); delivered == 0 {
		t.Fatalf("no subscriber for subject %q", subject)
	}
}

func TestTunnelWebSocketRejectsInvalidPort(t *testing.T) {
	env := newTestEnv(t, time.Second)
	rec, _, _, stop := startTunnelAgent(t, env)
	defer stop()

	for _, port := range []string{"0", "65536", "abc"} {
		res := env.do("GET", "/api/nodes/"+rec+"/tunnel/"+port+"/ws", "")
		if res.Code != 400 {
			t.Fatalf("port %q returned %d, want 400 (%s)", port, res.Code, res.Body.String())
		}
	}
}

func TestTunnelWebSocketMissingCapability(t *testing.T) {
	env := newTestEnv(t, time.Second)
	rec, _, _ := env.addNodeWithCapabilities("node-old", []string{"session.list"})

	res := env.do("GET", "/api/nodes/"+rec.ID+"/tunnel/5173/ws", "")
	if res.Code != 409 {
		t.Fatalf("status = %d, want 409 (%s)", res.Code, res.Body.String())
	}
}

func TestTunnelWebSocketBridgesBytes(t *testing.T) {
	env := newTestEnv(t, time.Second)
	nodeID, _, frames, stop := startTunnelAgent(t, env)
	defer stop()

	ws, _ := dialTunnel(t, env, nodeID, "5173")

	open := awaitForwarded(t, frames, "tunnel.open")
	var openParams tunnelOpenParams
	if err := json.Unmarshal(open.Params, &openParams); err != nil {
		t.Fatalf("decode tunnel.open params: %v", err)
	}
	if openParams.Port != 5173 || openParams.TunnelID == "" {
		t.Fatalf("tunnel.open params = %+v", openParams)
	}

	subject, err := messaging.ControlPlaneTunnelSubject(nodeID, openParams.TunnelID)
	if err != nil {
		t.Fatalf("tunnel subject: %v", err)
	}
	env.core.waitSubscribed(t, subject)

	publishTunnelEvent(t, env, nodeID, openParams.TunnelID, "tunnel.data",
		`{"tunnel_id":"`+openParams.TunnelID+`","seq":1,"data":"aGVsbG8="}`)

	messageType, data, err := ws.ReadMessage()
	if err != nil {
		t.Fatalf("read tunnel data: %v", err)
	}
	if messageType != websocket.BinaryMessage || string(data) != "hello" {
		t.Fatalf("got type %d data %q, want binary hello", messageType, data)
	}

	if err := ws.WriteMessage(websocket.BinaryMessage, []byte("ping")); err != nil {
		t.Fatalf("write browser bytes: %v", err)
	}
	write := awaitForwarded(t, frames, "tunnel.write")
	var writeParams tunnelWriteParams
	if err := json.Unmarshal(write.Params, &writeParams); err != nil {
		t.Fatalf("decode tunnel.write params: %v", err)
	}
	decoded, err := base64.StdEncoding.DecodeString(writeParams.Data)
	if err != nil {
		t.Fatalf("decode tunnel.write data: %v", err)
	}
	if string(decoded) != "ping" {
		t.Fatalf("tunnel.write data = %q, want %q", decoded, "ping")
	}

	_ = ws.Close()
	closeReq := awaitForwarded(t, frames, "tunnel.close")
	var closeParams tunnelIDParams
	if err := json.Unmarshal(closeReq.Params, &closeParams); err != nil {
		t.Fatalf("decode tunnel.close params: %v", err)
	}
	if closeParams.TunnelID != openParams.TunnelID {
		t.Fatalf("tunnel.close id = %q, want %q", closeParams.TunnelID, openParams.TunnelID)
	}
}

func TestTunnelWebSocketDropsOnSeqGap(t *testing.T) {
	env := newTestEnv(t, time.Second)
	nodeID, _, frames, stop := startTunnelAgent(t, env)
	defer stop()

	ws, _ := dialTunnel(t, env, nodeID, "5173")
	open := awaitForwarded(t, frames, "tunnel.open")
	var openParams tunnelOpenParams
	if err := json.Unmarshal(open.Params, &openParams); err != nil {
		t.Fatalf("decode tunnel.open params: %v", err)
	}
	subject, err := messaging.ControlPlaneTunnelSubject(nodeID, openParams.TunnelID)
	if err != nil {
		t.Fatalf("tunnel subject: %v", err)
	}
	env.core.waitSubscribed(t, subject)

	publishTunnelEvent(t, env, nodeID, openParams.TunnelID, "tunnel.data",
		`{"tunnel_id":"`+openParams.TunnelID+`","seq":2,"data":"aGk="}`)

	_ = ws.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, _, err := ws.ReadMessage(); err == nil {
		t.Fatal("bridge must close after a seq gap instead of delivering corrupted bytes")
	}
}

func TestTunnelWebSocketClosesOnNodeOffline(t *testing.T) {
	env := newTestEnv(t, time.Second)
	nodeID, _, frames, stop := startTunnelAgent(t, env)
	defer stop()

	ws, _ := dialTunnel(t, env, nodeID, "5173")
	if _, ok := <-frames; !ok {
		t.Fatal("agent request stream closed unexpectedly")
	}

	env.hub.Publish(event.Event{NodeID: nodeID, Type: "node.offline", Time: time.Now()})

	_ = ws.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, _, err := ws.ReadMessage(); err == nil {
		t.Fatal("bridge must close when the node goes offline")
	}
}

func TestTunnelLimitPerNode(t *testing.T) {
	env := newTestEnv(t, time.Second)
	for i := 0; i < tunnelPerNodeLimit; i++ {
		if !env.api.acquireTunnel("node-1") {
			t.Fatalf("acquire %d failed before the limit", i+1)
		}
	}
	if env.api.acquireTunnel("node-1") {
		t.Fatal("acquire must fail after the per-node limit")
	}
	env.api.releaseTunnel("node-1")
	if !env.api.acquireTunnel("node-1") {
		t.Fatal("release must free one slot")
	}
	for i := 0; i < tunnelPerNodeLimit; i++ {
		env.api.releaseTunnel("node-1")
	}
	if _, exists := env.api.tunnelActive["node-1"]; exists {
		t.Fatal("released node must be removed from the counter")
	}
}
