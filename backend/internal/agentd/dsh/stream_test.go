package dsh

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gorilla/websocket"
)

func TestOpenStreamReadsItemsUntilEnd(t *testing.T) {
	up := websocket.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		var open map[string]any
		_ = conn.ReadJSON(&open)
		if open["endpoint"] != "$events" {
			t.Errorf("endpoint = %v", open["endpoint"])
		}
		_ = conn.WriteJSON(map[string]any{"type": "item", "streamId": "x", "value": map[string]any{"n": 1}})
		_ = conn.WriteJSON(map[string]any{"type": "end", "streamId": "x"})
	}))
	defer srv.Close()

	c, _ := NewClient(srv.URL)
	s, err := c.OpenStream(context.Background(), "$events", map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	raw, err := s.Next(context.Background())
	if err != nil || !strings.Contains(string(raw), `"n":1`) {
		t.Fatalf("raw = %s, err = %v", raw, err)
	}
	if _, err := s.Next(context.Background()); !errors.Is(err, io.EOF) {
		t.Fatalf("err = %v, want EOF", err)
	}
}

func TestStreamNextReturnsServerError(t *testing.T) {
	up := websocket.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		_ = conn.ReadJSON(&map[string]any{})
		_ = conn.WriteJSON(map[string]any{"type": "error", "streamId": "x", "error": map[string]any{"message": "boom"}})
	}))
	defer srv.Close()

	c, _ := NewClient(srv.URL)
	s, err := c.OpenStream(context.Background(), "$events", map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.Next(context.Background()); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("err = %v, want boom", err)
	}
}

func TestStreamNextSkipsCancel(t *testing.T) {
	up := websocket.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		_ = conn.ReadJSON(&map[string]any{})
		_ = conn.WriteJSON(map[string]any{"type": "cancel", "streamId": "x"})
		_ = conn.WriteJSON(map[string]any{"type": "item", "streamId": "x", "value": map[string]any{"n": 2}})
	}))
	defer srv.Close()

	c, _ := NewClient(srv.URL)
	s, err := c.OpenStream(context.Background(), "$events", map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	raw, err := s.Next(context.Background())
	if err != nil || !strings.Contains(string(raw), `"n":2`) {
		t.Fatalf("raw = %s, err = %v", raw, err)
	}
}

func TestStreamNextRespectsCancelledContext(t *testing.T) {
	up := websocket.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}))
	defer srv.Close()

	c, _ := NewClient(srv.URL)
	s, err := c.OpenStream(context.Background(), "$events", map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.Next(ctx); err == nil {
		t.Fatal("want error on cancelled context")
	}
}
