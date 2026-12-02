package main

import (
	"context"
	"errors"
	"io/fs"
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
	dir := t.TempDir()
	err := runDshWith(context.Background(), dir, dshDeps{
		readInfo: func() (servicefile.DshInfo, error) { return servicefile.DshInfo{URL: "http://x/?token=t"}, nil },
		health:   func(context.Context, servicefile.DshInfo) error { return nil },
		register: func(_ context.Context, _ servicefile.DshInfo, got string) error { registered = got; return nil },
		open:     func(context.Context, string) error { return nil },
	})
	want, absErr := filepath.Abs(dir)
	if absErr != nil {
		t.Fatalf("filepath.Abs() error = %v", absErr)
	}
	if err != nil || registered != want {
		t.Fatalf("err = %v, registered = %q, want %q", err, registered, want)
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

func TestDshCommandRegistered(t *testing.T) {
	cmd := newDshCommand()
	if cmd.Use != "dsh [directory]" {
		t.Fatalf("Use = %q, want dsh [directory]", cmd.Use)
	}
	if !cmd.SilenceUsage {
		t.Fatal("SilenceUsage = false, want true")
	}
}
