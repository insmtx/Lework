package dsh

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gorilla/websocket"
)

// rpcServer 按 RPC 方法名回最小信封；inspect 用于断言请求体。
func rpcServer(t *testing.T, method, value string, inspect func(*testing.T, []byte)) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/"+method {
			t.Errorf("path = %s, want /api/%s", r.URL.Path, method)
		}
		if inspect != nil {
			body, _ := io.ReadAll(r.Body)
			inspect(t, body)
		}
		_, _ = w.Write([]byte(`{"type":"server-response","rpcId":"1","result":{"ok":true,"value":` + value + `}}`))
	}))
}

// decodeArgs 取出 payload.args；参数键由各方法决定。
func decodeArgs(t *testing.T, body []byte) map[string]json.RawMessage {
	t.Helper()
	var env struct {
		Payload struct {
			Args map[string]json.RawMessage `json:"args"`
		} `json:"payload"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		t.Fatalf("decode body %s: %v", body, err)
	}
	return env.Payload.Args
}

func TestListSessionItems(t *testing.T) {
	srv := rpcServer(t, "session/list",
		`{"items":[{"sessionId":"session-1","cwd":"/work","parentSessionId":"p0","running":true,`+
			`"projections":{"values":{"title":"T"}},"updatedAt":1700000000000}]}`,
		func(t *testing.T, body []byte) {
			if _, ok := decodeArgs(t, body)["_request"]; !ok {
				t.Errorf("args = %s, want _request key", body)
			}
		})
	defer srv.Close()

	c, _ := NewClient(srv.URL)
	items, err := c.ListSessionItems(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 {
		t.Fatalf("items = %+v", items)
	}
	got := items[0]
	if got.ID != "session-1" || got.Cwd != "/work" || got.Title != "T" || got.ParentID != "p0" || !got.Running {
		t.Fatalf("item = %+v", got)
	}
	if got.UpdatedAt.UnixMilli() != 1700000000000 {
		t.Fatalf("updatedAt = %v", got.UpdatedAt)
	}
}

func TestCreateSessionCreatesWorkspaceThenSession(t *testing.T) {
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		body, _ := io.ReadAll(r.Body)
		switch r.URL.Path {
		case "/api/workspace/create":
			if req := decodeArgs(t, body)["request"]; !strings.Contains(string(req), `"path":"/work"`) {
				t.Errorf("workspace args = %s", req)
			}
			_, _ = w.Write([]byte(`{"type":"server-response","rpcId":"1","result":{"ok":true,"value":{"workspace":{"id":"w1"},"created":true}}}`))
		case "/api/session/create":
			if req := decodeArgs(t, body)["request"]; !strings.Contains(string(req), `"cwd":"/work"`) {
				t.Errorf("session args = %s", req)
			}
			_, _ = w.Write([]byte(`{"type":"server-response","rpcId":"1","result":{"ok":true,"value":{"sessionId":"session-2"}}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c, _ := NewClient(srv.URL)
	item, err := c.CreateSession(context.Background(), "/work")
	if err != nil {
		t.Fatal(err)
	}
	if item.ID != "session-2" || item.Cwd != "/work" {
		t.Fatalf("item = %+v", item)
	}
	if len(paths) != 2 || paths[0] != "/api/workspace/create" || paths[1] != "/api/session/create" {
		t.Fatalf("paths = %v", paths)
	}
}

func TestCreateSessionRejectsEmptySessionID(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		value := `{"sessionId":""}`
		if r.URL.Path == "/api/workspace/create" {
			value = `{"workspace":{"id":"w1"},"created":true}`
		}
		_, _ = w.Write([]byte(`{"type":"server-response","rpcId":"1","result":{"ok":true,"value":` + value + `}}`))
	}))
	defer srv.Close()

	c, _ := NewClient(srv.URL)
	if _, err := c.CreateSession(context.Background(), "/work"); err == nil {
		t.Fatal("want error on empty sessionId")
	}
}

func TestCreateWorkspace(t *testing.T) {
	srv := rpcServer(t, "workspace/create", `{"workspace":{"id":"w1"},"created":false}`, func(t *testing.T, body []byte) {
		if req := decodeArgs(t, body)["request"]; !strings.Contains(string(req), `"path":"/w"`) {
			t.Errorf("args = %s", req)
		}
	})
	defer srv.Close()

	c, _ := NewClient(srv.URL)
	created, err := c.CreateWorkspace(context.Background(), "/w")
	if err != nil {
		t.Fatal(err)
	}
	if created {
		t.Fatal("created = true, want false")
	}
}

func TestSessionMutations(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name   string
		method string
		assert func(t *testing.T, body []byte)
		call   func(*Client) error
	}{
		{
			name:   "rename",
			method: "session/rename",
			assert: func(t *testing.T, body []byte) {
				req := string(decodeArgs(t, body)["request"])
				if !strings.Contains(req, `"sessionId":"s1"`) || !strings.Contains(req, `"title":"新标题"`) {
					t.Errorf("args = %s", req)
				}
			},
			call: func(c *Client) error { return c.RenameSession(ctx, "s1", "新标题") },
		},
		{
			name:   "cancel",
			method: "session/cancel",
			assert: func(t *testing.T, body []byte) {
				if req := string(decodeArgs(t, body)["request"]); !strings.Contains(req, `"sessionId":"s1"`) {
					t.Errorf("args = %s", req)
				}
			},
			call: func(c *Client) error { return c.CancelSession(ctx, "s1") },
		},
		{
			name:   "prompt",
			method: "session/prompt",
			assert: func(t *testing.T, body []byte) {
				var env struct {
					Payload struct {
						Args struct {
							Request struct {
								RequestID string `json:"requestId"`
								SessionID string `json:"sessionId"`
								Mode      string `json:"mode"`
								Content   []struct {
									Type string `json:"type"`
									Text string `json:"text"`
								} `json:"content"`
							} `json:"request"`
						} `json:"args"`
					} `json:"payload"`
				}
				if err := json.Unmarshal(body, &env); err != nil {
					t.Fatalf("decode body %s: %v", body, err)
				}
				req := env.Payload.Args.Request
				if req.RequestID == "" || req.SessionID != "s1" || req.Mode != "queue" {
					t.Errorf("request = %+v", req)
				}
				if len(req.Content) != 1 || req.Content[0].Type != "text" || req.Content[0].Text != "hello" {
					t.Errorf("content = %+v", req.Content)
				}
			},
			call: func(c *Client) error { return c.Prompt(ctx, "s1", "hello") },
		},
		{
			name:   "archive",
			method: "workspace/archiveSession",
			assert: func(t *testing.T, body []byte) {
				req := string(decodeArgs(t, body)["request"])
				if !strings.Contains(req, `"sessionId":"s1"`) || !strings.Contains(req, `"stopActivity":true`) {
					t.Errorf("args = %s", req)
				}
			},
			call: func(c *Client) error { return c.ArchiveSession(ctx, "s1") },
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := rpcServer(t, tc.method, `{}`, tc.assert)
			defer srv.Close()
			c, _ := NewClient(srv.URL)
			if err := tc.call(c); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestChangesSummary(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/changes.summary" {
			t.Errorf("path = %s", r.URL.Path)
		}
		q := r.URL.Query()
		if q.Get("sessionId") != "s1" || q.Get("seq") != "3" {
			t.Errorf("query = %s", r.URL.RawQuery)
		}
		_, _ = w.Write([]byte(`{"turn":2,"cwd":"/work","files":[` +
			`{"path":"a.go","display":"A","added":3,"deleted":1,"binary":true}],` +
			`"total":1,"added":3,"deleted":1}`))
	}))
	defer srv.Close()

	c, _ := NewClient(srv.URL)
	got, err := c.ChangesSummary(context.Background(), "s1", 3)
	if err != nil {
		t.Fatal(err)
	}
	if got.Turn != 2 || got.Cwd != "/work" || got.Total != 1 || got.Added != 3 || got.Deleted != 1 {
		t.Fatalf("summary = %+v", got)
	}
	if len(got.Files) != 1 || got.Files[0].Path != "a.go" || !got.Files[0].Binary || got.Files[0].Added != 3 {
		t.Fatalf("files = %+v", got.Files)
	}
}

func TestChangesDiff(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/changes.diff" {
			t.Errorf("path = %s", r.URL.Path)
		}
		q := r.URL.Query()
		if q.Get("sessionId") != "s1" || q.Get("seq") != "3" || q.Get("index") != "1" {
			t.Errorf("query = %s", r.URL.RawQuery)
		}
		_, _ = w.Write([]byte(`{"kind":"modify","before":"a","after":"b",` +
			`"hunks":[{"oldStart":1,"oldLines":2,"newStart":1,"newLines":2,"lines":["-a","+b"]}]}`))
	}))
	defer srv.Close()

	c, _ := NewClient(srv.URL)
	got, err := c.ChangesDiff(context.Background(), "s1", 3, 1)
	if err != nil {
		t.Fatal(err)
	}
	if got.Kind != "modify" || len(got.Hunks) != 1 {
		t.Fatalf("diff = %+v", got)
	}
	h := got.Hunks[0]
	if h.OldStart != 1 || h.OldLines != 2 || h.NewStart != 1 || h.NewLines != 2 || len(h.Lines) != 2 {
		t.Fatalf("hunk = %+v", h)
	}
}

func TestChangesNotFoundMapsToSentinel(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer srv.Close()

	c, _ := NewClient(srv.URL)
	if _, err := c.ChangesSummary(context.Background(), "s1", 3); !errors.Is(err, ErrNoChanges) {
		t.Fatalf("summary err = %v, want ErrNoChanges", err)
	}
	if _, err := c.ChangesDiff(context.Background(), "s1", 3, 0); !errors.Is(err, ErrNoChanges) {
		t.Fatalf("diff err = %v, want ErrNoChanges", err)
	}
}

func TestCreateTerminalParsesTopLevelInfo(t *testing.T) {
	srv := rpcServer(t, "terminal/create", `{"id":"term-1","controllerId":"ctl-1","cols":80,"rows":24}`, func(t *testing.T, body []byte) {
		args := decodeArgs(t, body)
		if string(args["agentId"]) != `"session-1"` {
			t.Errorf("agentId = %s", args["agentId"])
		}
		var req struct {
			ID   string `json:"id"`
			Cols int    `json:"cols"`
			Rows int    `json:"rows"`
		}
		if err := json.Unmarshal(args["request"], &req); err != nil {
			t.Fatalf("decode request %s: %v", args["request"], err)
		}
		if len(req.ID) != 36 || req.Cols != 80 || req.Rows != 24 {
			t.Errorf("request = %+v", req)
		}
	})
	defer srv.Close()

	c, _ := NewClient(srv.URL)
	info, err := c.CreateTerminal(context.Background(), "session-1", 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	if info.ID != "term-1" || info.ControllerID != "ctl-1" {
		t.Fatalf("info = %+v", info)
	}
}

func TestCreateTerminalRejectsEmptyID(t *testing.T) {
	srv := rpcServer(t, "terminal/create", `{"id":"","controllerId":"ctl-1"}`, nil)
	defer srv.Close()

	c, _ := NewClient(srv.URL)
	if _, err := c.CreateTerminal(context.Background(), "session-1", 80, 24); err == nil {
		t.Fatal("want error on empty terminal id")
	}
}

func TestTerminalWriteSendsRawText(t *testing.T) {
	srv := rpcServer(t, "terminal/write", `null`, func(t *testing.T, body []byte) {
		args := decodeArgs(t, body)
		if string(args["agentId"]) != `"session-1"` || string(args["id"]) != `"term-1"` ||
			string(args["attachmentId"]) != `"ctl-1"` {
			t.Errorf("args = %s", body)
		}
		var data string
		if err := json.Unmarshal(args["data"], &data); err != nil {
			t.Fatalf("decode data %s: %v", args["data"], err)
		}
		if data != "echo hi\n" {
			t.Fatalf("data = %q, want raw text", data)
		}
	})
	defer srv.Close()

	c, _ := NewClient(srv.URL)
	if err := c.WriteTerminal(context.Background(), "session-1", "term-1", "ctl-1", []byte("echo hi\n")); err != nil {
		t.Fatal(err)
	}
}

func TestTerminalResizeAndClose(t *testing.T) {
	cases := []struct {
		name   string
		method string
		assert func(t *testing.T, body []byte)
		call   func(*Client) error
	}{
		{
			name:   "resize",
			method: "terminal/resize",
			assert: func(t *testing.T, body []byte) {
				args := decodeArgs(t, body)
				if string(args["agentId"]) != `"session-1"` || string(args["id"]) != `"term-1"` ||
					string(args["attachmentId"]) != `"ctl-1"` ||
					string(args["cols"]) != `100` || string(args["rows"]) != `40` {
					t.Errorf("args = %s", body)
				}
			},
			call: func(c *Client) error {
				return c.ResizeTerminal(context.Background(), "session-1", "term-1", "ctl-1", 100, 40)
			},
		},
		{
			name:   "close",
			method: "terminal/close",
			assert: func(t *testing.T, body []byte) {
				args := decodeArgs(t, body)
				if string(args["agentId"]) != `"session-1"` || string(args["id"]) != `"term-1"` {
					t.Errorf("args = %s", body)
				}
			},
			call: func(c *Client) error { return c.CloseTerminal(context.Background(), "session-1", "term-1") },
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := rpcServer(t, tc.method, `null`, tc.assert)
			defer srv.Close()
			c, _ := NewClient(srv.URL)
			if err := tc.call(c); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestFollowTerminalPassesStreamArgs(t *testing.T) {
	up := websocket.Upgrader{}
	frames := make(chan map[string]any, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		var frame map[string]any
		if err := conn.ReadJSON(&frame); err != nil {
			return
		}
		frames <- frame
		_ = conn.WriteJSON(map[string]any{"type": "end", "streamId": "x"})
	}))
	defer srv.Close()

	c, _ := NewClient(srv.URL)
	s, err := c.FollowTerminal(context.Background(), "session-1", "term-1", "ctl-1")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	frame := <-frames
	if frame["endpoint"] != "terminal/follow" {
		t.Fatalf("endpoint = %v", frame["endpoint"])
	}
	payload, _ := frame["payload"].(map[string]any)
	args, _ := payload["args"].(map[string]any)
	if args["agentId"] != "session-1" || args["id"] != "term-1" || args["attachmentId"] != "ctl-1" {
		t.Fatalf("args = %+v", args)
	}
}

func TestSessionListProjectsModelSelection(t *testing.T) {
	srv := rpcServer(t, "session/list",
		`{"items":[{"sessionId":"session-1","cwd":"/work","projections":{"values":{`+
			`"title":"T","modelSelection":{"lastUsed":{"provider":"a","model":"old"},`+
			`"next":{"provider":"b","model":"new"}}}}}]}`, nil)
	defer srv.Close()

	c, _ := NewClient(srv.URL)
	items, err := c.ListSessionItems(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 {
		t.Fatalf("items = %+v", items)
	}
	if items[0].Model == nil || items[0].Model.ProviderID != "b" || items[0].Model.ID != "new" {
		t.Fatalf("Model = %+v, want next model b/new", items[0].Model)
	}
}

func TestSessionListFallsBackToLastUsed(t *testing.T) {
	srv := rpcServer(t, "session/list",
		`{"items":[{"sessionId":"session-1","cwd":"/work","projections":{"values":{`+
			`"modelSelection":{"lastUsed":{"provider":"a","model":"m"},"next":null}}}}]}`, nil)
	defer srv.Close()

	c, _ := NewClient(srv.URL)
	items, err := c.ListSessionItems(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if items[0].Model == nil || items[0].Model.ProviderID != "a" || items[0].Model.ID != "m" {
		t.Fatalf("Model = %+v, want lastUsed model a/m", items[0].Model)
	}
}

func TestModelCatalogMapsGroupsAndDefault(t *testing.T) {
	srv := rpcServer(t, "session/modelCatalog",
		`{"default":{"provider":"p","model":"m"},`+
			`"groups":[{"id":"p","name":"Provider P","models":[{"id":"m","name":"Model M"}]}],`+
			`"failures":[]}`,
		func(t *testing.T, body []byte) {
			if args := decodeArgs(t, body); len(args) != 0 {
				t.Errorf("args = %s, want empty object", body)
			}
		})
	defer srv.Close()

	c, _ := NewClient(srv.URL)
	catalog, err := c.ModelCatalog(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(catalog.Groups) != 1 || catalog.Groups[0].ID != "p" ||
		len(catalog.Groups[0].Models) != 1 || catalog.Groups[0].Models[0].ID != "m" {
		t.Fatalf("Groups = %+v", catalog.Groups)
	}
	if catalog.Default.Provider != "p" || catalog.Default.Model != "m" {
		t.Fatalf("Default = %+v", catalog.Default)
	}
}

func TestModelCatalogAllProvidersFailedReturnsError(t *testing.T) {
	srv := rpcServer(t, "session/modelCatalog",
		`{"default":{"provider":"","model":""},"groups":[],`+
			`"failures":[{"id":"p","name":"P","message":"boom"}]}`, nil)
	defer srv.Close()

	c, _ := NewClient(srv.URL)
	if _, err := c.ModelCatalog(context.Background()); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("ModelCatalog() error = %v, want failure message", err)
	}
}

func TestSelectModelSendsSessionProviderModel(t *testing.T) {
	srv := rpcServer(t, "session/selectModel", `{"selected":{"provider":"p","model":"m"}}`,
		func(t *testing.T, body []byte) {
			request, ok := decodeArgs(t, body)["request"]
			if !ok {
				t.Fatalf("args missing request: %s", body)
			}
			var got struct {
				SessionID string `json:"sessionId"`
				Provider  string `json:"provider"`
				Model     string `json:"model"`
			}
			if err := json.Unmarshal(request, &got); err != nil {
				t.Fatal(err)
			}
			if got.SessionID != "session-1" || got.Provider != "p" || got.Model != "m" {
				t.Fatalf("request = %+v", got)
			}
		})
	defer srv.Close()

	c, _ := NewClient(srv.URL)
	if err := c.SelectModel(context.Background(), "session-1", "p", "m"); err != nil {
		t.Fatal(err)
	}
}
