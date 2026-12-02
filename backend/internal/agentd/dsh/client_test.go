package dsh

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestClientAuthenticateAndCall(t *testing.T) {
	var gotAuth, gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			gotAuth = r.URL.Query().Get("token")
			http.SetCookie(w, &http.Cookie{Name: "dsh-auth-abc", Value: "1", Path: "/"})
			http.Redirect(w, r, "/", http.StatusSeeOther)
		case "/api/session/list":
			cookie, err := r.Cookie("dsh-auth-abc")
			if err != nil || cookie.Value != "1" {
				t.Errorf("cookie missing: %v", err)
			}
			body, _ := io.ReadAll(r.Body)
			gotBody = string(body)
			_, _ = w.Write([]byte(`{"type":"server-response","rpcId":"1","result":{"ok":true,"value":{"sessions":[]}}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c, err := NewClient(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Authenticate(context.Background(), "tok"); err != nil {
		t.Fatal(err)
	}
	if gotAuth != "tok" {
		t.Fatalf("token = %q", gotAuth)
	}
	raw, err := c.CallKey(context.Background(), "session/list", "_request", map[string]any{})
	if err != nil || string(raw) != `{"sessions":[]}` {
		t.Fatalf("raw = %s, err = %v", raw, err)
	}
	if !strings.Contains(gotBody, `"_request"`) || !strings.Contains(gotBody, `"type":"client-request"`) {
		t.Fatalf("body = %s", gotBody)
	}
	// DSH 只接受字符串 rpcId；数字会让真实服务端起 400 或无法回包。
	if !strings.Contains(gotBody, `"rpcId":"`) {
		t.Fatalf("body rpcId is not a string: %s", gotBody)
	}
}

func TestClientCallReturnsServerError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"type":"server-response","rpcId":"1","result":{"ok":false,"error":{"message":"boom"}}}`))
	}))
	defer srv.Close()
	c, _ := NewClient(srv.URL)
	_, err := c.Call(context.Background(), "session/create", map[string]any{})
	if err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("err = %v", err)
	}
}

func TestClientGetJSON(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("limit") != "5" || r.URL.Query().Get("cursor") != "abc" {
			t.Errorf("query = %s", r.URL.RawQuery)
		}
		if r.URL.Query().Get("fail") == "1" {
			http.Error(w, "nope", http.StatusInternalServerError)
			return
		}
		_, _ = w.Write([]byte(`{"items":["a"]}`))
	}))
	defer srv.Close()

	c, err := NewClient(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		Items []string `json:"items"`
	}
	query := url.Values{"limit": {"5"}, "cursor": {"abc"}}
	if err := c.GetJSON(context.Background(), "/api/session/page", query, &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Items) != 1 || out.Items[0] != "a" {
		t.Fatalf("out = %+v", out)
	}

	query.Set("fail", "1")
	if err := c.GetJSON(context.Background(), "/api/session/page", query, &out); err == nil {
		t.Fatal("want error on non-2xx")
	}
}

func TestClientPostEventsResult(t *testing.T) {
	var gotPath, gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		body, _ := io.ReadAll(r.Body)
		gotBody = string(body)
		// 回显 rpcId：客户端按信封校验响应。
		var req struct {
			RPCID string `json:"rpcId"`
		}
		_ = json.Unmarshal(body, &req)
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"type":"server-response","rpcId":%q,"result":{"ok":true}}`, req.RPCID)
	}))
	defer srv.Close()

	c, err := NewClient(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	value := map[string]any{"status": "done"}
	if err := c.PostEventsResult(context.Background(), "c1", "e1", value); err != nil {
		t.Fatal(err)
	}
	if gotPath != "/api/$events/result" {
		t.Fatalf("path = %q", gotPath)
	}
	var body struct {
		Payload struct {
			Args struct {
				ClientID string `json:"clientId"`
				EventID  string `json:"eventId"`
				Outcome  struct {
					Kind  string         `json:"kind"`
					Value map[string]any `json:"value"`
				} `json:"outcome"`
			} `json:"args"`
		} `json:"payload"`
	}
	if err := json.Unmarshal([]byte(gotBody), &body); err != nil {
		t.Fatalf("decode body %s: %v", gotBody, err)
	}
	if body.Payload.Args.ClientID != "c1" || body.Payload.Args.EventID != "e1" || body.Payload.Args.Outcome.Kind != "result" {
		t.Fatalf("body = %s", gotBody)
	}
	var envelope struct {
		Type   string `json:"type"`
		Method string `json:"method"`
	}
	if err := json.Unmarshal([]byte(gotBody), &envelope); err != nil {
		t.Fatalf("decode envelope %s: %v", gotBody, err)
	}
	if envelope.Type != "client-request" || envelope.Method != "$events/result" {
		t.Fatalf("envelope = %+v", envelope)
	}
	if body.Payload.Args.Outcome.Value["status"] != "done" {
		t.Fatalf("outcome value = %+v", body.Payload.Args.Outcome.Value)
	}
}

func TestNewClientIgnoresTokenQuery(t *testing.T) {
	c, err := NewClient("http://127.0.0.1:4098/?token=secret")
	if err != nil {
		t.Fatal(err)
	}
	if c.baseURL != "http://127.0.0.1:4098" {
		t.Fatalf("baseURL = %q, want origin without token query", c.baseURL)
	}
}
