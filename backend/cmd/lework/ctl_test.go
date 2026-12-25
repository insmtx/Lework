package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/insmtx/lework/backend/internal/agentd/credential"
	"github.com/insmtx/lework/backend/internal/ctlclient"
	"github.com/insmtx/lework/backend/pkg/ctlapi"
)

func writeTempCredential(t *testing.T, raw string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "node.credential")
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatalf("write credential: %v", err)
	}
	return path
}

func TestCtlScheduleCreateSendsInterval(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/ctl/v1/meta":
			_, _ = w.Write([]byte(`{"data":{"api_version":"v1","node_id":"n1","features":["schedules","projects","run"]}}`))
		case "/api/ctl/v1/schedules":
			body, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(body, &got)
			_, _ = w.Write([]byte(`{"data":{"id":"sch_1","cadence":"interval","interval_minutes":120}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cmd := newCtlCommand()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"schedule", "create", "--server", srv.URL, "--credential", writeTempCredential(t, "secret"), "--json",
		"--project", "p1", "--name", "巡检", "--instruction", "检查", "--every", "2h"})

	if err := cmd.Execute(); err != nil {
		t.Fatalf("execute: %v", err)
	}
	if got["cadence"] != "interval" || got["interval_minutes"].(float64) != 120 {
		t.Fatalf("payload = %v", got)
	}
	if !strings.Contains(out.String(), `"ok":true`) {
		t.Fatalf("output = %s", out.String())
	}
}

func TestCtlProjectArchiveSendsFlag(t *testing.T) {
	var paths []string
	var got []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/ctl/v1/meta":
			_, _ = w.Write([]byte(`{"data":{"api_version":"v1","features":["project-archive"]}}`))
		default:
			paths = append(paths, r.Method+" "+r.URL.Path)
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			got = append(got, body)
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer srv.Close()

	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"project", "archive", "p1", "--json"}, `"ok":true`},
		{[]string{"project", "unarchive", "p1"}, "已取消归档项目 p1"},
	} {
		cmd := newCtlCommand()
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(io.Discard)
		cmd.SetArgs(append(tc.args, "--server", srv.URL, "--credential", writeTempCredential(t, "secret")))
		if err := cmd.Execute(); err != nil {
			t.Fatalf("execute %v: %v", tc.args, err)
		}
		if !strings.Contains(out.String(), tc.want) {
			t.Fatalf("output for %v = %q, want %s", tc.args, out.String(), tc.want)
		}
	}
	if len(paths) != 2 || paths[0] != "PUT /api/ctl/v1/projects/p1/archived" ||
		paths[1] != "PUT /api/ctl/v1/projects/p1/archived" {
		t.Fatalf("paths = %v", paths)
	}
	if got[0]["archived"] != true || got[1]["archived"] != false {
		t.Fatalf("bodies = %v", got)
	}
}

func TestCtlRejectsMissingCredential(t *testing.T) {
	cmd := newCtlCommand()
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	cmd.SetArgs([]string{"schedule", "list", "--server", "http://127.0.0.1:1", "--credential", filepath.Join(t.TempDir(), "nope")})
	if err := cmd.Execute(); exitCode(err) != 3 {
		t.Fatalf("exit = %d, err = %v", exitCode(err), err)
	}
}

func TestCtlDryRunSendsNothing(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("dry-run must not call %s", r.URL.Path)
	}))
	defer srv.Close()

	cmd := newCtlCommand()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"schedule", "create", "--server", srv.URL, "--credential", writeTempCredential(t, "secret"), "--dry-run",
		"--project", "p1", "--name", "n", "--instruction", "i", "--every", "2h"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("execute: %v", err)
	}
	if !strings.Contains(out.String(), `"interval_minutes":120`) {
		t.Fatalf("dry-run output = %s", out.String())
	}
}

func TestCtlEveryParsing(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want int
		ok   bool
	}{
		{"5m", 5, true},
		{"90m", 90, true},
		{"2h", 120, true},
		{"1d", 1440, true},
		{"4m", 0, false},
		{"2x", 0, false},
		{"", 0, false},
	} {
		got, err := parseEveryMinutes(tc.raw)
		if (err == nil) != tc.ok || got != tc.want {
			t.Fatalf("parseEveryMinutes(%q) = %d, %v", tc.raw, got, err)
		}
	}
}

func TestCtlUpdateIntervalClearsClock(t *testing.T) {
	cmd := newCtlCommand()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"schedule", "update", "sch_1", "--dry-run", "--every", "90m"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("execute: %v", err)
	}
	for _, want := range []string{`"cadence":"interval"`, `"interval_minutes":90`, `"hour":0`, `"days_of_week":[]`} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("dry-run output missing %s:\n%s", want, out.String())
		}
	}
}

func TestCtlRejectsConflictingCadence(t *testing.T) {
	cmd := newCtlCommand()
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	cmd.SetArgs([]string{"schedule", "create", "--project", "p", "--name", "n", "--instruction", "i",
		"--every", "2h", "--daily", "09:00"})
	if err := cmd.Execute(); exitCode(err) != 2 {
		t.Fatalf("exit = %d, err = %v", exitCode(err), err)
	}
}

func TestCtlCredentialCandidatesIncludeAgentDefault(t *testing.T) {
	want := credential.DefaultPath(defaultConfigPath())
	candidates := credentialCandidates()
	found := false
	seen := make(map[string]bool, len(candidates))
	for _, path := range candidates {
		if seen[path] {
			t.Fatalf("duplicate credential candidate %q in %v", path, candidates)
		}
		seen[path] = true
		if path == want {
			found = true
		}
	}
	if !found {
		t.Fatalf("candidates %v missing agent default %q", candidates, want)
	}
}

func TestCtlRejectsMissingServerFeature(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/ctl/v1/meta" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(`{"data":{"api_version":"v1","features":["schedules","projects"]}}`))
	}))
	defer srv.Close()

	cmd := newCtlCommand()
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	cmd.SetArgs([]string{"schedule", "list", "--server", srv.URL, "--credential", writeTempCredential(t, "secret")})
	err := cmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "required features") || !strings.Contains(err.Error(), "run") {
		t.Fatalf("err = %v", err)
	}
	if exitCode(err) != 1 {
		t.Fatalf("exit = %d, err = %v", exitCode(err), err)
	}
}

func TestCtlExitCodeNodeUnclaimed(t *testing.T) {
	err := &ctlclient.APIError{Code: ctlapi.CodeNodeUnclaimed, Message: "node is not claimed"}
	if got := exitCode(err); got != 3 {
		t.Fatalf("exitCode(node_unclaimed) = %d, want 3", got)
	}
}

func TestCtlScheduleRunsUsesLimit(t *testing.T) {
	var gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/ctl/v1/meta":
			_, _ = w.Write([]byte(`{"data":{"api_version":"v1","features":["projects","schedules","run","runs","output"]}}`))
		case "/api/ctl/v1/schedules/sch_1/runs":
			gotQuery = r.URL.RawQuery
			_, _ = w.Write([]byte(`{"data":[{"id":7,"trigger":"scheduled","status":"sent","at":"2026-12-05T21:00:00Z"}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cmd := newCtlCommand()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(io.Discard)
	cmd.SetArgs([]string{"schedule", "runs", "sch_1", "--limit", "5",
		"--server", srv.URL, "--credential", writeTempCredential(t, "secret"), "--json"})

	if err := cmd.Execute(); err != nil {
		t.Fatalf("execute: %v", err)
	}
	if gotQuery != "limit=5" {
		t.Fatalf("query = %q, want limit=5", gotQuery)
	}
	if !strings.Contains(out.String(), `"trigger":"scheduled"`) {
		t.Fatalf("output = %s", out.String())
	}
}

func TestCtlScheduleOutputPrintsReplyOnly(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/ctl/v1/meta":
			_, _ = w.Write([]byte(`{"data":{"api_version":"v1","features":["projects","schedules","run","runs","output"]}}`))
		case "/api/ctl/v1/schedules/sch_1/output":
			_, _ = w.Write([]byte(`{"data":{"run_id":7,"status":"sent","at":"2026-12-05T21:00:00Z","session_id":"s1","reply":"# 日报\n- 完成 A"}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cmd := newCtlCommand()
	var out, stderr bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&stderr)
	cmd.SetArgs([]string{"schedule", "output", "sch_1",
		"--server", srv.URL, "--credential", writeTempCredential(t, "secret")})

	if err := cmd.Execute(); err != nil {
		t.Fatalf("execute: %v", err)
	}
	if out.String() != "# 日报\n- 完成 A\n" {
		t.Fatalf("stdout = %q, want reply only", out.String())
	}
	if !strings.Contains(stderr.String(), "运行 7") {
		t.Fatalf("stderr = %q", stderr.String())
	}
}

func TestCtlTaskListSendsLocalDayWindow(t *testing.T) {
	var gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/ctl/v1/meta":
			_, _ = w.Write([]byte(`{"data":{"api_version":"v1","features":["projects","schedules","run","tasks"]}}`))
		case "/api/ctl/v1/tasks":
			gotQuery = r.URL.RawQuery
			_, _ = w.Write([]byte(`{"data":[{"id":"ses_1","title":"日报","outcome":"succeeded","updated_at":"2026-12-07T19:24:31+08:00"}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cmd := newCtlCommand()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(io.Discard)
	cmd.SetArgs([]string{"task", "list", "--date", "2026-12-07",
		"--server", srv.URL, "--credential", writeTempCredential(t, "secret")})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("execute: %v", err)
	}
	if !strings.Contains(gotQuery, "since=2026-12-07T00%3A00%3A00") || !strings.Contains(gotQuery, "until=2026-12-08T00%3A00%3A00") {
		t.Fatalf("query = %q", gotQuery)
	}
	if !strings.Contains(out.String(), "日报") {
		t.Fatalf("output = %s", out.String())
	}
}

func TestCtlTaskListAllNodesSendsFlag(t *testing.T) {
	var gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/ctl/v1/meta":
			_, _ = w.Write([]byte(`{"data":{"api_version":"v1","features":["tasks","nodes"]}}`))
		case "/api/ctl/v1/tasks":
			gotQuery = r.URL.RawQuery
			_, _ = w.Write([]byte(`{"data":[{"id":"ses_1","node_id":"n2","title":"日报","updated_at":"2026-12-07T19:24:31+08:00"}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cmd := newCtlCommand()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(io.Discard)
	cmd.SetArgs([]string{"task", "list", "--all-nodes", "--date", "2026-12-07",
		"--server", srv.URL, "--credential", writeTempCredential(t, "secret"), "--json"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("execute: %v", err)
	}
	if !strings.Contains(gotQuery, "all_nodes=true") {
		t.Fatalf("query = %q, want all_nodes=true", gotQuery)
	}
	if !strings.Contains(out.String(), `"node_id":"n2"`) {
		t.Fatalf("output = %s", out.String())
	}
}

func TestCtlNodeListReturnsOwnerNodes(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/ctl/v1/meta":
			_, _ = w.Write([]byte(`{"data":{"api_version":"v1","features":["nodes"]}}`))
		case "/api/ctl/v1/nodes":
			_, _ = w.Write([]byte(`{"data":[{"id":"n1","name":"笔记本","connected":true},{"id":"n2","name":"台式机","connected":false}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cmd := newCtlCommand()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(io.Discard)
	cmd.SetArgs([]string{"node", "list", "--server", srv.URL,
		"--credential", writeTempCredential(t, "secret"), "--json"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("execute: %v", err)
	}
	if !strings.Contains(out.String(), `"id":"n1"`) || !strings.Contains(out.String(), `"id":"n2"`) {
		t.Fatalf("output = %s", out.String())
	}
}

func TestCtlTaskListRejectsBadDate(t *testing.T) {
	cmd := newCtlCommand()
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	cmd.SetArgs([]string{"task", "list", "--date", "2026/12/07"})
	err := cmd.Execute()
	if err == nil || exitCode(err) != 2 {
		t.Fatalf("err = %v, exit = %d", err, exitCode(err))
	}
}
