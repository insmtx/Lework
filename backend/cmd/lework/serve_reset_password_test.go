package main

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/insmtx/lework/backend/internal/controlplane/authn"
	"github.com/insmtx/lework/backend/internal/controlplane/store"
)

func TestResetUserPassword(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer func() { _ = st.Close() }()

	hash, err := authn.HashPassword("oldpassword1")
	if err != nil {
		t.Fatalf("hash old password: %v", err)
	}
	user, err := st.CreateUser(ctx, store.User{
		Email:        "User@Example.com",
		PasswordHash: hash,
		Role:         "user",
		Status:       "active",
	})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	tokenHash := authn.HashToken("existing-session")
	if _, err := st.CreateSession(ctx, user.ID, tokenHash, "test", time.Hour); err != nil {
		t.Fatalf("create session: %v", err)
	}

	got, err := resetUserPassword(ctx, st, " user@example.com ", "newpassword1")
	if err != nil {
		t.Fatalf("resetUserPassword: %v", err)
	}
	if got.ID != user.ID || got.Email != "user@example.com" {
		t.Fatalf("returned user = %+v, want id %q and normalized email", got, user.ID)
	}

	updated, found, err := st.UserByID(ctx, user.ID)
	if err != nil || !found {
		t.Fatalf("reload user = %+v, %v, %v", updated, found, err)
	}
	if !authn.VerifyPassword(updated.PasswordHash, "newpassword1") {
		t.Fatal("new password does not verify")
	}
	if authn.VerifyPassword(updated.PasswordHash, "oldpassword1") {
		t.Fatal("old password still verifies")
	}
	if _, found, err := st.SessionByTokenHash(ctx, tokenHash); err != nil || found {
		t.Fatalf("old session still present: found=%v err=%v", found, err)
	}
}

func TestResetUserPasswordRejectsShortPassword(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer func() { _ = st.Close() }()

	hash, _ := authn.HashPassword("oldpassword1")
	if _, err := st.CreateUser(ctx, store.User{Email: "a@b.c", PasswordHash: hash, Role: "user", Status: "active"}); err != nil {
		t.Fatalf("create user: %v", err)
	}

	if _, err := resetUserPassword(ctx, st, "a@b.c", "short"); err == nil {
		t.Fatal("expected short password to be rejected")
	}
}

func TestResetUserPasswordRejectsUnknownEmail(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer func() { _ = st.Close() }()

	if _, err := resetUserPassword(ctx, st, "nobody@example.com", "newpassword1"); err == nil || !errors.Is(err, store.ErrUserNotFound) {
		t.Fatalf("error = %v, want ErrUserNotFound", err)
	}
}
