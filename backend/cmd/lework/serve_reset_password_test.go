package main

import (
	"bytes"
	"context"
	"strings"
	"testing"

	appconfig "github.com/insmtx/lework/backend/config"
	"github.com/insmtx/lework/backend/internal/controlplane/authn"
	"github.com/insmtx/lework/backend/internal/controlplane/store"
)

func TestServeResetPasswordCommand(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer func() { _ = st.Close() }()

	hash, _ := authn.HashPassword("oldpassword1")
	if _, err := st.CreateUser(ctx, store.User{Email: "admin", PasswordHash: hash, Role: "admin", Status: "active"}); err != nil {
		t.Fatalf("create user: %v", err)
	}

	cmd := newServeResetPasswordCommand(func(appconfig.DatabaseConfig) (*store.Store, error) {
		return st, nil
	})
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs([]string{"admin", "--password", "newpassword1", "--database-url", "postgres://example/db"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("execute: %v", err)
	}
	if !strings.Contains(out.String(), "admin") {
		t.Fatalf("output %q does not mention the account", out.String())
	}
	if strings.Contains(out.String(), "newpassword1") {
		t.Fatal("output leaked the new password")
	}
}

func TestServeResetPasswordCommandRequiresDatabaseURL(t *testing.T) {
	cmd := newServeResetPasswordCommand(func(appconfig.DatabaseConfig) (*store.Store, error) {
		t.Fatal("store must not open without a database url")
		return nil, nil
	})
	cmd.SetArgs([]string{"admin", "--password", "newpassword1"})
	err := cmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "database url is required") {
		t.Fatalf("error = %v, want database url error", err)
	}
}
