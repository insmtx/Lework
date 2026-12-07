package handler

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net"
	"testing"
	"time"

	"github.com/insmtx/lework/backend/internal/agentd/protocol"
)

// listenLoopback starts a real loopback server so dial/read/write paths are
// exercised without a fake stream.
func listenLoopback(t *testing.T) net.Listener {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen loopback: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	return ln
}

func listenerPort(t *testing.T, ln net.Listener) int {
	t.Helper()
	addr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatalf("unexpected address type %T", ln.Addr())
	}
	return addr.Port
}

func nextEvent(t *testing.T, events <-chan protocol.Event) protocol.Event {
	t.Helper()
	select {
	case ev := <-events:
		return ev
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for a tunnel event")
		return protocol.Event{}
	}
}

func decodeTunnelPayload(t *testing.T, ev protocol.Event) (tunnelPayload, []byte) {
	t.Helper()
	var payload tunnelPayload
	if err := json.Unmarshal(ev.Data, &payload); err != nil {
		t.Fatalf("decode %s payload: %v", ev.Type, err)
	}
	if payload.Data == "" {
		return payload, nil
	}
	data, err := base64.StdEncoding.DecodeString(payload.Data)
	if err != nil {
		t.Fatalf("decode %s base64: %v", ev.Type, err)
	}
	return payload, data
}

func TestTunnelOpenWriteReadClose(t *testing.T) {
	ln := listenLoopback(t)
	events := make(chan protocol.Event, 16)
	manager := newTunnelManager(events)

	accepted := make(chan net.Conn, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		accepted <- conn
	}()

	if err := manager.open("t1", listenerPort(t, ln)); err != nil {
		t.Fatalf("open: %v", err)
	}

	var server net.Conn
	select {
	case server = <-accepted:
	case <-time.After(2 * time.Second):
		t.Fatal("agent did not connect to the loopback listener")
	}
	defer server.Close()

	if err := manager.write("t1", []byte("ping")); err != nil {
		t.Fatalf("write: %v", err)
	}
	got := make([]byte, 4)
	if _, err := server.Read(got); err != nil {
		t.Fatalf("server read: %v", err)
	}
	if string(got) != "ping" {
		t.Fatalf("server read %q, want %q", got, "ping")
	}

	if _, err := server.Write([]byte("pong")); err != nil {
		t.Fatalf("server write: %v", err)
	}
	ev := nextEvent(t, events)
	if ev.Type != "tunnel.data" {
		t.Fatalf("event type = %q, want tunnel.data", ev.Type)
	}
	payload, data := decodeTunnelPayload(t, ev)
	if payload.TunnelID != "t1" || payload.Seq != 1 {
		t.Fatalf("payload = %+v, want tunnel_id t1 seq 1", payload)
	}
	if string(data) != "pong" {
		t.Fatalf("data = %q, want %q", data, "pong")
	}

	// 对端关闭走 readLoop 的 EOF 分支，控制面必须收到 tunnel.close 才会结束
	// 浏览器连接。
	if err := server.Close(); err != nil {
		t.Fatalf("server close: %v", err)
	}
	closeEv := nextEvent(t, events)
	if closeEv.Type != "tunnel.close" {
		t.Fatalf("event type = %q, want tunnel.close", closeEv.Type)
	}
	if payload, _ := decodeTunnelPayload(t, closeEv); payload.TunnelID != "t1" {
		t.Fatalf("close payload = %+v, want tunnel_id t1", payload)
	}

	// 本端主动 close 幂等，不回显事件。
	if err := manager.close("t1"); err != nil {
		t.Fatalf("close: %v", err)
	}
}

func TestTunnelOpenRejectsUnlistenedPort(t *testing.T) {
	ln := listenLoopback(t)
	port := listenerPort(t, ln)
	_ = ln.Close()

	manager := newTunnelManager(make(chan protocol.Event, 1))
	if err := manager.open("t1", port); err == nil {
		t.Fatal("open on a closed port must fail")
	}
}

func TestTunnelOpenRejectsInvalidPort(t *testing.T) {
	manager := newTunnelManager(make(chan protocol.Event, 1))
	for _, port := range []int{0, -1, 65536} {
		if err := manager.open("t1", port); err == nil {
			t.Fatalf("port %d must be rejected", port)
		}
	}
}

func TestTunnelReadChunksAt32KiB(t *testing.T) {
	ln := listenLoopback(t)
	events := make(chan protocol.Event, 16)
	manager := newTunnelManager(events)

	accepted := make(chan net.Conn, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		accepted <- conn
	}()

	if err := manager.open("t1", listenerPort(t, ln)); err != nil {
		t.Fatalf("open: %v", err)
	}
	var server net.Conn
	select {
	case server = <-accepted:
	case <-time.After(2 * time.Second):
		t.Fatal("agent did not connect")
	}
	defer server.Close()

	payload := bytes.Repeat([]byte("x"), 70<<10)
	if _, err := server.Write(payload); err != nil {
		t.Fatalf("server write: %v", err)
	}

	var received []byte
	for seq := int64(1); seq <= 3; seq++ {
		ev := nextEvent(t, events)
		body, data := decodeTunnelPayload(t, ev)
		if body.Seq != seq {
			t.Fatalf("seq = %d, want %d", body.Seq, seq)
		}
		if len(data) > tunnelChunk {
			t.Fatalf("chunk %d has %d bytes, want at most %d", seq, len(data), tunnelChunk)
		}
		received = append(received, data...)
	}
	if !bytes.Equal(received, payload) {
		t.Fatalf("reassembled %d bytes, want %d", len(received), len(payload))
	}
	_ = manager.close("t1")
}

func TestHandlerDispatchesTunnelMethods(t *testing.T) {
	h := New(&fakeOpenCode{}, fakeSupervisor{})
	ln := listenLoopback(t)

	accepted := make(chan net.Conn, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		accepted <- conn
	}()

	openParams, _ := json.Marshal(tunnelOpenParams{TunnelID: "t1", Port: listenerPort(t, ln)})
	if _, err := h.Handle(context.Background(), "tunnel.open", openParams); err != nil {
		t.Fatalf("tunnel.open: %v", err)
	}
	var server net.Conn
	select {
	case server = <-accepted:
	case <-time.After(2 * time.Second):
		t.Fatal("handler did not connect")
	}
	defer server.Close()

	writeParams, _ := json.Marshal(tunnelWriteParams{
		TunnelID: "t1",
		Data:     base64.StdEncoding.EncodeToString([]byte("hi")),
	})
	if _, err := h.Handle(context.Background(), "tunnel.write", writeParams); err != nil {
		t.Fatalf("tunnel.write: %v", err)
	}
	got := make([]byte, 2)
	if _, err := server.Read(got); err != nil {
		t.Fatalf("server read: %v", err)
	}
	if string(got) != "hi" {
		t.Fatalf("server read %q, want %q", got, "hi")
	}

	if _, err := server.Write([]byte("ok")); err != nil {
		t.Fatalf("server write: %v", err)
	}
	ev := nextEvent(t, h.StreamEvents())
	if ev.Type != "tunnel.data" {
		t.Fatalf("event type = %q, want tunnel.data", ev.Type)
	}
	if _, data := decodeTunnelPayload(t, ev); string(data) != "ok" {
		t.Fatalf("data = %q, want %q", data, "ok")
	}

	closeParams, _ := json.Marshal(tunnelIDParams{TunnelID: "t1"})
	if err := server.Close(); err != nil {
		t.Fatalf("server close: %v", err)
	}
	if ev := nextEvent(t, h.StreamEvents()); ev.Type != "tunnel.close" {
		t.Fatalf("event type = %q, want tunnel.close", ev.Type)
	}
	if _, err := h.Handle(context.Background(), "tunnel.close", closeParams); err != nil {
		t.Fatalf("tunnel.close: %v", err)
	}
}

func TestTunnelWriteRejectsOversizedChunk(t *testing.T) {
	ln := listenLoopback(t)
	manager := newTunnelManager(make(chan protocol.Event, 1))
	accepted := make(chan net.Conn, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		accepted <- conn
	}()
	if err := manager.open("t1", listenerPort(t, ln)); err != nil {
		t.Fatalf("open: %v", err)
	}
	select {
	case conn := <-accepted:
		defer conn.Close()
	case <-time.After(2 * time.Second):
		t.Fatal("agent did not connect")
	}

	if err := manager.write("t1", bytes.Repeat([]byte("x"), tunnelChunk+1)); err == nil {
		t.Fatalf("write larger than %d bytes must fail", tunnelChunk)
	}
	_ = manager.close("t1")
}
