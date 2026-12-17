package store

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/insmtx/lework/backend/internal/controlplane/authn"
)

// newTestStore 返回用完即关的内存库；名字与计划里的调用保持一致，
// 让后续任务的测试无需关心底层装配差异。
func newTestStore(t *testing.T) *Store {
	t.Helper()
	return openTestStore(t)
}

func TestCreateUserNormalizesEmailAndRejectsDuplicates(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	u, err := s.CreateUser(ctx, User{Email: " Alice@Example.COM ", PasswordHash: "x", Role: "admin", Status: "active"})
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if u.Email != "alice@example.com" {
		t.Fatalf("email = %q", u.Email)
	}
	if u.ID == "" {
		t.Fatal("empty id")
	}
	if _, err := s.CreateUser(ctx, User{Email: "alice@example.com", PasswordHash: "y"}); err == nil {
		t.Fatal("duplicate email accepted")
	}
}

// TestCreateUserKeepsProvidedID 固化注册流程依赖：邀请码记录的未来用户 ID
// 必须与最终落库的 ID 一致，否则 used_by 指向一个不存在的账号。
func TestCreateUserKeepsProvidedID(t *testing.T) {
	s := newTestStore(t)
	const id = "user-preset-id"

	u, err := s.CreateUser(context.Background(), User{
		ID: id, Email: "preset@example.com", PasswordHash: "x", Role: "user", Status: "active",
	})
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if u.ID != id {
		t.Fatalf("id = %q, want the caller-provided %q", u.ID, id)
	}

	generated, err := s.CreateUser(context.Background(), User{Email: "generated@example.com", PasswordHash: "x"})
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if generated.ID == "" {
		t.Fatal("CreateUser did not generate an id when none was provided")
	}
}

// TestTouchSessionUpdatesExpiryAndLastSeen 固化滑动续期的写入语义：一次
// UPDATE 同时刷新过期时间与活跃时间，且续期后的会话仍能按令牌哈希读到。
func TestTouchSessionUpdatesExpiryAndLastSeen(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	u, err := s.CreateUser(ctx, User{Email: "touch@example.com", PasswordHash: "x", Role: "user", Status: "active"})
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	_, hash, err := authn.NewToken()
	if err != nil {
		t.Fatalf("NewToken: %v", err)
	}
	session, err := s.CreateSession(ctx, u.ID, hash, "test", time.Minute)
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	expiresAt := time.Now().UTC().Add(48 * time.Hour)
	lastSeen := time.Now().UTC().Add(-2 * time.Hour)
	if err := s.TouchSession(ctx, session.ID, expiresAt, lastSeen); err != nil {
		t.Fatalf("TouchSession: %v", err)
	}

	got, ok, err := s.SessionByTokenHash(ctx, hash)
	if err != nil || !ok {
		t.Fatalf("SessionByTokenHash = %v, %v", ok, err)
	}
	if !got.ExpiresAt.After(time.Now().Add(47 * time.Hour)) {
		t.Fatalf("ExpiresAt = %s, want the renewed value near %s", got.ExpiresAt, expiresAt)
	}
	if !got.LastSeenAt.Before(time.Now().Add(-time.Hour)) {
		t.Fatalf("LastSeenAt = %s, want the stale value near %s", got.LastSeenAt, lastSeen)
	}

	if err := s.TouchSession(ctx, "missing-session", time.Now(), time.Now()); err == nil {
		t.Fatal("TouchSession accepted an unknown session")
	}
	if err := s.TouchSession(ctx, " ", time.Now(), time.Now()); err == nil {
		t.Fatal("TouchSession accepted a blank session id")
	}
}

func TestSessionLookupRejectsExpired(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	u, _ := s.CreateUser(ctx, User{Email: "a@b.c", PasswordHash: "x"})
	raw, hash, _ := authn.NewToken()
	_ = raw
	if _, err := s.CreateSession(ctx, u.ID, hash, "test", time.Minute); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if _, ok, _ := s.SessionByTokenHash(ctx, hash); !ok {
		t.Fatal("fresh session not found")
	}
	if _, err := s.CreateSession(ctx, u.ID, authn.HashToken("expired"), "test", -time.Minute); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if _, ok, _ := s.SessionByTokenHash(ctx, authn.HashToken("expired")); ok {
		t.Fatal("expired session accepted")
	}
}

// 改密/禁用依赖 DeleteUserSessions 一次清空该用户全部会话，这里连同
// 用户查询与单条会话删除一起覆盖，避免这些方法只被间接使用。
func TestUserLookupAndSessionDeletion(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	if n, err := s.CountUsers(ctx); err != nil || n != 0 {
		t.Fatalf("CountUsers on empty store = %d, %v", n, err)
	}

	u, err := s.CreateUser(ctx, User{Email: "Bob@Example.com", PasswordHash: "x"})
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if n, err := s.CountUsers(ctx); err != nil || n != 1 {
		t.Fatalf("CountUsers = %d, %v", n, err)
	}

	if got, ok, err := s.UserByEmail(ctx, " BOB@example.com "); err != nil || !ok || got.ID != u.ID {
		t.Fatalf("UserByEmail = %+v, %v, %v", got, ok, err)
	}
	if _, ok, err := s.UserByEmail(ctx, "nobody@example.com"); err != nil || ok {
		t.Fatalf("UserByEmail miss = %v, %v", ok, err)
	}
	if got, ok, err := s.UserByID(ctx, u.ID); err != nil || !ok || got.Email != "bob@example.com" {
		t.Fatalf("UserByID = %+v, %v, %v", got, ok, err)
	}
	if _, ok, err := s.UserByID(ctx, "missing"); err != nil || ok {
		t.Fatalf("UserByID miss = %v, %v", ok, err)
	}

	_, first, _ := authn.NewToken()
	_, second, _ := authn.NewToken()
	for _, hash := range []string{first, second} {
		if _, err := s.CreateSession(ctx, u.ID, hash, "test", time.Hour); err != nil {
			t.Fatalf("CreateSession: %v", err)
		}
	}

	session, ok, err := s.SessionByTokenHash(ctx, first)
	if err != nil || !ok {
		t.Fatalf("SessionByTokenHash = %v, %v", ok, err)
	}
	if session.UserID != u.ID {
		t.Fatalf("session user = %q, want %q", session.UserID, u.ID)
	}

	if err := s.DeleteSession(ctx, session.ID); err != nil {
		t.Fatalf("DeleteSession: %v", err)
	}
	if _, ok, _ := s.SessionByTokenHash(ctx, first); ok {
		t.Fatal("deleted session still visible")
	}
	if err := s.DeleteSession(ctx, session.ID); err != nil {
		t.Fatalf("DeleteSession on missing row should be harmless: %v", err)
	}

	if err := s.DeleteUserSessions(ctx, u.ID); err != nil {
		t.Fatalf("DeleteUserSessions: %v", err)
	}
	if _, ok, _ := s.SessionByTokenHash(ctx, second); ok {
		t.Fatal("sessions survived DeleteUserSessions")
	}
}

func TestCreateUserDuplicateReturnsErrEmailTaken(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	if _, err := s.CreateUser(ctx, User{Email: "taken@example.com", PasswordHash: "x"}); err != nil {
		t.Fatalf("first CreateUser: %v", err)
	}
	if _, err := s.CreateUser(ctx, User{Email: "TAKEN@example.com", PasswordHash: "y"}); !errors.Is(err, ErrEmailTaken) {
		t.Fatalf("duplicate CreateUser error = %v, want ErrEmailTaken", err)
	}
}

func TestCreateUserConcurrentDuplicate(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	start := make(chan struct{})
	errs := make(chan error, 2)
	var wg sync.WaitGroup
	for _, hash := range []string{"a", "b"} {
		wg.Add(1)
		go func(hash string) {
			defer wg.Done()
			<-start
			_, err := s.CreateUser(ctx, User{Email: "race@example.com", PasswordHash: hash})
			errs <- err
		}(hash)
	}
	close(start)
	wg.Wait()
	close(errs)

	succeeded, taken := 0, 0
	for err := range errs {
		switch {
		case err == nil:
			succeeded++
		case errors.Is(err, ErrEmailTaken):
			taken++
		default:
			t.Fatalf("unexpected concurrent CreateUser error: %v", err)
		}
	}
	if succeeded != 1 || taken != 1 {
		t.Fatalf("concurrent CreateUser succeeded=%d taken=%d, want 1 and 1", succeeded, taken)
	}
}

func TestCreateUserWithSessionCreatesUserAndSession(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	const tokenHash = "new-session-hash"

	user, session, err := s.CreateUserWithSession(ctx, User{
		Email:        " New@Example.com ",
		PasswordHash: "hash-value",
		Role:         "user",
		Status:       "active",
	}, tokenHash, "test-agent", time.Hour)
	if err != nil {
		t.Fatalf("CreateUserWithSession: %v", err)
	}
	if user.Email != "new@example.com" || user.Role != "user" || user.Status != "active" {
		t.Fatalf("created user = %+v, want normalized active user", user)
	}
	if session.UserID != user.ID || session.TokenHash != tokenHash {
		t.Fatalf("created session = %+v, want user %q and token hash %q", session, user.ID, tokenHash)
	}

	stored, found, err := s.UserByEmail(ctx, "new@example.com")
	if err != nil || !found || stored.PasswordHash != "hash-value" {
		t.Fatalf("stored user = %+v, found=%v, err=%v", stored, found, err)
	}
	got, ok, err := s.SessionByTokenHash(ctx, tokenHash)
	if err != nil || !ok || got.UserID != user.ID {
		t.Fatalf("SessionByTokenHash = %+v, %v, %v", got, ok, err)
	}
}

func TestCreateUserWithSessionRollsBackOnSessionFailure(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	existing, err := s.CreateUser(ctx, User{Email: "existing@example.com", PasswordHash: "x"})
	if err != nil {
		t.Fatalf("create existing user: %v", err)
	}
	const tokenHash = "occupied-token-hash"
	if _, err := s.CreateSession(ctx, existing.ID, tokenHash, "test", time.Hour); err != nil {
		t.Fatalf("create existing session: %v", err)
	}

	_, _, err = s.CreateUserWithSession(ctx, User{
		Email:        "rolled-back@example.com",
		PasswordHash: "x",
		Role:         "user",
		Status:       "active",
	}, tokenHash, "test", time.Hour)
	if err == nil {
		t.Fatal("CreateUserWithSession accepted a duplicate token hash")
	}
	if _, found, lookupErr := s.UserByEmail(ctx, "rolled-back@example.com"); lookupErr != nil || found {
		t.Fatalf("rolled-back user found=%v, err=%v; want not found", found, lookupErr)
	}
}

// TestFirstAdminUserReturnsOldestActiveAdmin 固化本机语义选中的账号：
// 最早创建且仍可用的管理员。
func TestFirstAdminUserReturnsOldestActiveAdmin(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	hash, _ := authn.HashPassword("password123")
	first, _ := st.CreateUser(ctx, User{Email: "first@example.com", PasswordHash: hash, Role: "admin", Status: "active"})
	_, _ = st.CreateUser(ctx, User{Email: "second@example.com", PasswordHash: hash, Role: "admin", Status: "active"})
	_, _ = st.CreateUser(ctx, User{Email: "u@example.com", PasswordHash: hash, Role: "user", Status: "active"})

	got, ok, err := st.FirstAdminUser(ctx)
	if err != nil || !ok {
		t.Fatalf("FirstAdminUser = %v, %v; want found", ok, err)
	}
	if got.ID != first.ID {
		t.Fatalf("FirstAdminUser = %q, want oldest admin %q", got.ID, first.ID)
	}
}
