package accounts

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/insmtx/lework/backend/internal/controlplane/authn"
	"github.com/insmtx/lework/backend/internal/controlplane/store"
)

func newRegisterTestStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func TestRegisterCreatesUserAndSession(t *testing.T) {
	ctx := context.Background()
	st := newRegisterTestStore(t)

	result, err := Register(ctx, st, RegisterInput{
		Email:      " New@Example.com ",
		Password:   "secret-password",
		UserAgent:  "test-agent",
		SessionTTL: time.Hour,
	})
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	if result.User.Email != "new@example.com" || result.User.Role != "user" || result.User.Status != "active" {
		t.Fatalf("registered user = %+v, want normalized active user", result.User)
	}
	stored, found, err := st.UserByEmail(ctx, "new@example.com")
	if err != nil || !found {
		t.Fatalf("stored user found=%v, err=%v", found, err)
	}
	if !authn.VerifyPassword(stored.PasswordHash, "secret-password") {
		t.Fatal("stored password hash does not verify")
	}
	if result.SessionToken == "" {
		t.Fatal("Register returned an empty session token")
	}
	session, ok, err := st.SessionByTokenHash(ctx, authn.HashToken(result.SessionToken))
	if err != nil || !ok {
		t.Fatalf("session lookup found=%v, err=%v", ok, err)
	}
	if session.UserID != result.User.ID {
		t.Fatalf("session user = %q, want %q", session.UserID, result.User.ID)
	}
}

func TestRegisterRejectsDuplicateEmail(t *testing.T) {
	ctx := context.Background()
	st := newRegisterTestStore(t)
	input := RegisterInput{Email: "dupe@example.com", Password: "secret-password", SessionTTL: time.Hour}
	if _, err := Register(ctx, st, input); err != nil {
		t.Fatalf("first Register: %v", err)
	}
	input.Email = " DUPE@example.com "
	if _, err := Register(ctx, st, input); !errors.Is(err, store.ErrEmailTaken) {
		t.Fatalf("duplicate Register error = %v, want ErrEmailTaken", err)
	}
}

func TestRegisterRejectsInvalidInput(t *testing.T) {
	ctx := context.Background()
	st := newRegisterTestStore(t)
	cases := []struct {
		name     string
		email    string
		password string
	}{
		{name: "blank email", email: "  ", password: "secret-password"},
		{name: "short password", email: "a@example.com", password: "short"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Register(ctx, st, RegisterInput{
				Email:      tc.email,
				Password:   tc.password,
				SessionTTL: time.Hour,
			})
			if !errors.Is(err, ErrInvalidRegistration) {
				t.Fatalf("Register error = %v, want ErrInvalidRegistration", err)
			}
		})
	}
	count, err := st.CountUsers(ctx)
	if err != nil || count != 0 {
		t.Fatalf("CountUsers = %d, %v; want 0 after rejected input", count, err)
	}
}
