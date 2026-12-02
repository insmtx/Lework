package main

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/insmtx/lework/backend/internal/agentd/servicefile"
)

func TestDshCommandMissingServiceFile(t *testing.T) {
	err := runDshWith(context.Background(), "", dshDeps{
		readInfo: func() (servicefile.DshInfo, error) { return servicefile.DshInfo{}, fs.ErrNotExist },
	})
	if err == nil || !strings.Contains(err.Error(), "lework agent") {
		t.Fatalf("err = %v", err)
	}
}

func TestDshCommandHeadlessPrintsURL(t *testing.T) {
	var printed string
	err := runDshWith(context.Background(), "", dshDeps{
		readInfo: func() (servicefile.DshInfo, error) { return servicefile.DshInfo{URL: "http://x/?token=t"}, nil },
		health:   func(context.Context, servicefile.DshInfo) error { return nil },
		open:     func(context.Context, string) error { return errors.New("no desktop") },
		printURL: func(u string) { printed = u },
	})
	if err != nil || printed != "http://x/?token=t" {
		t.Fatalf("err = %v, printed = %q", err, printed)
	}
}

func TestDshCommandRegistersDirectory(t *testing.T) {
	var registered string
	// chdir into a temp dir and pass a relative path so only filepath.Abs can
	// make the registered value absolute.
	dir := t.TempDir()
	t.Chdir(dir)
	if err := os.Mkdir(filepath.Join(dir, "proj"), 0o755); err != nil {
		t.Fatal(err)
	}
	err := runDshWith(context.Background(), "proj", dshDeps{
		readInfo: func() (servicefile.DshInfo, error) { return servicefile.DshInfo{URL: "http://x/?token=t"}, nil },
		health:   func(context.Context, servicefile.DshInfo) error { return nil },
		register: func(_ context.Context, _ servicefile.DshInfo, got string) error { registered = got; return nil },
		open:     func(context.Context, string) error { return nil },
	})
	want := filepath.Join(dir, "proj")
	if err != nil || registered != want {
		t.Fatalf("err = %v, registered = %q, want %q", err, registered, want)
	}
	if !filepath.IsAbs(registered) {
		t.Fatalf("registered = %q, want an absolute path", registered)
	}
}

func TestDshCommandRejectsMissingDirectory(t *testing.T) {
	called := false
	err := runDshWith(context.Background(), filepath.Join(t.TempDir(), "missing"), dshDeps{
		readInfo: func() (servicefile.DshInfo, error) { return servicefile.DshInfo{URL: "http://x/?token=t"}, nil },
		health:   func(context.Context, servicefile.DshInfo) error { return nil },
		register: func(context.Context, servicefile.DshInfo, string) error { called = true; return nil },
		open:     func(context.Context, string) error { return nil },
	})
	if err == nil || !strings.Contains(err.Error(), "not accessible") {
		t.Fatalf("err = %v, want a missing-directory error", err)
	}
	if called {
		t.Fatal("register must not run for a missing directory")
	}
}

func TestDshCommandHealthFailure(t *testing.T) {
	sentinel := errors.New("dsh is not ready")
	called := false
	err := runDshWith(context.Background(), "/work", dshDeps{
		readInfo: func() (servicefile.DshInfo, error) { return servicefile.DshInfo{URL: "http://x/?token=t"}, nil },
		health:   func(context.Context, servicefile.DshInfo) error { return sentinel },
		register: func(context.Context, servicefile.DshInfo, string) error { called = true; return nil },
		open:     func(context.Context, string) error { called = true; return nil },
	})
	if !errors.Is(err, sentinel) {
		t.Fatalf("err = %v, want the health error", err)
	}
	if called {
		t.Fatal("register or open was called after a health failure")
	}
}

func TestDshCommandNoDirectorySkipsRegister(t *testing.T) {
	err := runDshWith(context.Background(), "", dshDeps{
		readInfo: func() (servicefile.DshInfo, error) { return servicefile.DshInfo{URL: "http://x/?token=t"}, nil },
		health:   func(context.Context, servicefile.DshInfo) error { return nil },
		register: func(context.Context, servicefile.DshInfo, string) error {
			t.Fatal("register was called without a directory")
			return nil
		},
		open: func(context.Context, string) error { return nil },
	})
	if err != nil {
		t.Fatalf("err = %v", err)
	}
}

func TestDshCommandReadErrorWrapped(t *testing.T) {
	sentinel := errors.New("permission denied")
	err := runDshWith(context.Background(), "", dshDeps{
		readInfo: func() (servicefile.DshInfo, error) { return servicefile.DshInfo{}, sentinel },
	})
	if !errors.Is(err, sentinel) {
		t.Fatalf("err = %v, want the read error", err)
	}
	if !strings.Contains(err.Error(), "read") {
		t.Fatalf("err = %v, want a read hint", err)
	}
}

func TestDshCommandRegistered(t *testing.T) {
	cmd := newDshCommand()
	if cmd.Use != "dsh [directory]" {
		t.Fatalf("Use = %q, want dsh [directory]", cmd.Use)
	}
	if !cmd.SilenceUsage {
		t.Fatal("SilenceUsage = false, want true")
	}

	root := newRootCommand()
	found, _, err := root.Find([]string{"dsh"})
	if err != nil {
		t.Fatalf("find dsh command: %v", err)
	}
	if found == nil || found.Name() != "dsh" {
		t.Fatalf("dsh command = %v, want the registered subcommand", found)
	}
}

func TestWaitDshReadyAcceptsTokenRedirect(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("token") == "" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		http.SetCookie(w, &http.Cookie{Name: "session", Value: "s"})
		http.Redirect(w, r, "/", http.StatusSeeOther)
	}))
	defer srv.Close()

	info := servicefile.DshInfo{URL: srv.URL + "/?token=t", Token: "t"}
	if err := waitDshReady(context.Background(), info); err != nil {
		t.Fatalf("waitDshReady() error = %v, want the 303 accepted", err)
	}
}

func TestWaitDshReadyRejectsStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer srv.Close()

	err := waitDshReady(context.Background(), servicefile.DshInfo{URL: srv.URL})
	if err == nil || !strings.Contains(err.Error(), "500") {
		t.Fatalf("err = %v, want a 500 status error", err)
	}
}

func TestRegisterDshWorkspaceUsesAPIPath(t *testing.T) {
	var postPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/":
			if r.URL.Query().Get("token") != "t" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			http.Redirect(w, r, "/", http.StatusSeeOther)
		case r.Method == http.MethodPost && r.URL.Path == "/api/workspace/create":
			postPath = r.URL.Path
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"type":"server-response","rpcId":"1","result":{"ok":true,"value":{"created":true}}}`))
		default:
			postPath = r.URL.Path
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	info := servicefile.DshInfo{URL: srv.URL + "/?token=t", Token: "t"}
	if err := registerDshWorkspace(context.Background(), info, "/work"); err != nil {
		t.Fatalf("registerDshWorkspace() error = %v, want nil", err)
	}
	if postPath != "/api/workspace/create" {
		t.Fatalf("post path = %q, want /api/workspace/create", postPath)
	}
}
