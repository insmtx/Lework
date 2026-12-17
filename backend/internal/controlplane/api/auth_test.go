package api

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/insmtx/lework/backend/internal/controlplane/authn"
	"github.com/insmtx/lework/backend/internal/controlplane/authz"
	"github.com/insmtx/lework/backend/internal/controlplane/store"
)

const (
	// testLoginPassword 满足创建账号时的最小长度，避免登录用例依赖灰色地带。
	testLoginPassword = "correct-horse-battery"
)

// authBody 是登录、注册与初始化的响应体形状，测试按线上格式断言，
// 不依赖包内结构体。
type authBody struct {
	User *struct {
		ID     string `json:"id"`
		Email  string `json:"email"`
		Role   string `json:"role"`
		Status string `json:"status"`
	} `json:"user"`
	Token string `json:"token"`
}

// meBody 是 GET /api/me 的响应体形状；local/admin_token 没有对应用户，
// 因此 user 允许为 null。
type meBody struct {
	Kind string        `json:"kind"`
	Role string        `json:"role"`
	User *authBodyUser `json:"user"`
}

// authBodyUser 是 meBody 里内嵌的用户记录。
type authBodyUser struct {
	ID     string `json:"id"`
	Email  string `json:"email"`
	Role   string `json:"role"`
	Status string `json:"status"`
}

// sessionCookieFrom 从响应里取出会话 cookie，没有则返回 nil。
func sessionCookieFrom(t *testing.T, rec *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()

	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == authz.DefaultCookieName {
			return cookie
		}
	}
	return nil
}

// createTestUser 直接写库创建账号，绕过接口层的长度校验，
// 便于覆盖「老账号密码较短」的登录路径。
func createTestUser(t *testing.T, env *testEnv, email, password, role, status string) store.User {
	t.Helper()

	hash, err := authn.HashPassword(password)
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}
	user, err := env.store.CreateUser(context.Background(), store.User{
		Email:        email,
		PasswordHash: hash,
		Role:         role,
		Status:       status,
	})
	if err != nil {
		t.Fatalf("create user %q: %v", email, err)
	}
	return user
}

// resolvePrincipal 按生产顺序解析一次请求，模拟中间件交给 handler 的身份。
func resolvePrincipal(t *testing.T, env *testEnv, cookie *http.Cookie) authz.Principal {
	t.Helper()

	req := httptest.NewRequest(http.MethodGet, "/api/me", nil)
	req.RemoteAddr = "203.0.113.5:1234"
	req.AddCookie(&http.Cookie{Name: cookie.Name, Value: cookie.Value})
	principal, ok, err := env.resolver.Resolve(req)
	if err != nil || !ok {
		t.Fatalf("resolve session principal = %+v, %v, %v", principal, ok, err)
	}
	return principal
}

// TestLoginSetsCookieAndWrongPasswordIsIndistinguishable 固化登录成功时的
// 会话下发，以及「账号不存在」与「密码错误」必须给出完全相同的响应。
func TestLoginSetsCookieAndWrongPasswordIsIndistinguishable(t *testing.T) {
	env := newTestEnv(t, time.Second)
	user := createTestUser(t, env, "a@b.c", "secret", "admin", "active")

	rec := env.do(http.MethodPost, "/api/auth/login", `{"email":"a@b.c","password":"secret"}`)
	requireStatus(t, rec, http.StatusOK)
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", got)
	}

	cookie := sessionCookieFrom(t, rec)
	if cookie == nil {
		t.Fatal("no session cookie")
	}
	if !cookie.HttpOnly {
		t.Error("cookie is not HttpOnly")
	}
	if cookie.SameSite != http.SameSiteStrictMode {
		t.Errorf("cookie SameSite = %v, want Strict", cookie.SameSite)
	}
	if cookie.Path != "/" {
		t.Errorf("cookie Path = %q, want /", cookie.Path)
	}
	if cookie.Secure {
		t.Error("cookie is Secure over plain HTTP")
	}
	if cookie.MaxAge <= 0 {
		t.Errorf("cookie MaxAge = %d, want a persistent session", cookie.MaxAge)
	}

	body := decodeBody[authBody](t, rec)
	if body.User == nil || body.User.ID != user.ID || body.User.Email != "a@b.c" || body.User.Role != "admin" {
		t.Fatalf("login user = %+v, want %s a@b.c admin", body.User, user.ID)
	}
	if body.Token == "" || body.Token != cookie.Value {
		t.Fatalf("body token does not match the cookie value")
	}
	if _, ok, err := env.store.SessionByTokenHash(context.Background(), authn.HashToken(body.Token)); err != nil || !ok {
		t.Fatalf("session lookup by token hash = %v, %v", ok, err)
	}
	if strings.Contains(rec.Body.String(), user.PasswordHash) {
		t.Fatal("login response leaked the password hash")
	}

	wrong := env.do(http.MethodPost, "/api/auth/login", `{"email":"a@b.c","password":"nope"}`)
	missing := env.do(http.MethodPost, "/api/auth/login", `{"email":"x@y.z","password":"nope"}`)
	requireStatus(t, wrong, http.StatusUnauthorized)
	requireStatus(t, missing, http.StatusUnauthorized)
	if wrong.Body.String() != missing.Body.String() {
		t.Fatalf("error bodies differ: %q vs %q", wrong.Body.String(), missing.Body.String())
	}
	if got := wrong.Body.String(); got != `{"code":"invalid_credentials","message":"invalid_credentials"}`+"\n" {
		t.Fatalf("error body = %q", got)
	}
}

// TestLoginSetsSecureCookieOnTLS 校验 HTTPS 下 cookie 带 Secure 标记。
func TestLoginSetsSecureCookieOnTLS(t *testing.T) {
	env := newTestEnv(t, time.Second)
	createTestUser(t, env, "a@b.c", testLoginPassword, "admin", "active")

	req := httptest.NewRequest(http.MethodPost, "/api/auth/login",
		strings.NewReader(`{"email":"a@b.c","password":"`+testLoginPassword+`"}`))
	req.Header.Set("Content-Type", "application/json")
	req.TLS = &tls.ConnectionState{}
	rec := httptest.NewRecorder()
	env.mux.ServeHTTP(rec, req)

	requireStatus(t, rec, http.StatusOK)
	cookie := sessionCookieFrom(t, rec)
	if cookie == nil {
		t.Fatal("no session cookie")
	}
	if !cookie.Secure {
		t.Error("cookie is not Secure over TLS")
	}
}

// TestLoginRejectsMalformedInput 固化输入校验边界：空邮箱是调用方错误，
// 空密码则与密码错误共用同一条拒绝路径，避免变成账号存在性的旁路。
func TestLoginRejectsMalformedInput(t *testing.T) {
	env := newTestEnv(t, time.Second)
	createTestUser(t, env, "a@b.c", testLoginPassword, "admin", "active")

	blankEmail := env.do(http.MethodPost, "/api/auth/login", `{"email":"  ","password":"whatever1"}`)
	requireErrorCode(t, blankEmail, http.StatusBadRequest, "invalid_request")

	blankPassword := env.do(http.MethodPost, "/api/auth/login", `{"email":"a@b.c","password":""}`)
	requireErrorCode(t, blankPassword, http.StatusUnauthorized, "invalid_credentials")
}

// TestLoginRefusesDisabledAccount 确保停用账号拿不到会话，且响应与密码错误一致。
func TestLoginRefusesDisabledAccount(t *testing.T) {
	env := newTestEnv(t, time.Second)
	createTestUser(t, env, "off@example.com", testLoginPassword, "user", "disabled")

	rec := env.do(http.MethodPost, "/api/auth/login",
		`{"email":"off@example.com","password":"`+testLoginPassword+`"}`)
	requireErrorCode(t, rec, http.StatusUnauthorized, "invalid_credentials")
	if cookie := sessionCookieFrom(t, rec); cookie != nil {
		t.Fatalf("disabled account received a cookie: %+v", cookie)
	}
}

// TestLoginRateLimitsFailedAttempts 覆盖登录失败限流：同一「邮箱 + 来源 IP」
// 连续 10 次失败后第 11 次 429 并带 Retry-After；不同邮箱有自己的预算。
func TestLoginRateLimitsFailedAttempts(t *testing.T) {
	env := newTestEnv(t, time.Second)
	createTestUser(t, env, "a@b.c", testLoginPassword, "admin", "active")

	// 大小写与空白不同的邮箱必须落到同一个计数键。
	body := `{"email":"  A@B.C ","password":"wrong-password"}`
	for i := 0; i < loginAttemptsPerIdentity; i++ {
		requireStatus(t, env.do(http.MethodPost, "/api/auth/login", body), http.StatusUnauthorized)
	}

	limited := env.do(http.MethodPost, "/api/auth/login", body)
	requireErrorCode(t, limited, http.StatusTooManyRequests, "too_many_attempts")
	if got := limited.Header().Get("Retry-After"); got != "60" {
		t.Fatalf("Retry-After = %q, want 60", got)
	}

	// 另一个邮箱使用独立的计数键，仍然得到统一的 401。
	other := env.do(http.MethodPost, "/api/auth/login",
		`{"email":"other@example.com","password":"wrong-password"}`)
	requireStatus(t, other, http.StatusUnauthorized)
}

// TestLoginSuccessReleasesAttemptBudget 证明成功登录会归还 allow 预占的额度：
// 9 次失败后成功一次，紧接着的失败仍是 401 而不是 429。
func TestLoginSuccessReleasesAttemptBudget(t *testing.T) {
	env := newTestEnv(t, time.Second)
	createTestUser(t, env, "a@b.c", testLoginPassword, "admin", "active")

	wrong := `{"email":"a@b.c","password":"wrong-password"}`
	for i := 0; i < loginAttemptsPerIdentity-1; i++ {
		requireStatus(t, env.do(http.MethodPost, "/api/auth/login", wrong), http.StatusUnauthorized)
	}

	ok := env.do(http.MethodPost, "/api/auth/login",
		`{"email":"a@b.c","password":"`+testLoginPassword+`"}`)
	requireStatus(t, ok, http.StatusOK)

	requireStatus(t, env.do(http.MethodPost, "/api/auth/login", wrong), http.StatusUnauthorized)
}

func TestAuthMethodsPublicAndMinimal(t *testing.T) {
	env := newTestEnvWithAuth(t, time.Second, AuthConfig{SessionTTL: time.Hour, RegistrationMode: "open"})
	rec := env.doNoPrincipal(http.MethodGet, "/api/auth/methods", "") // 不带任何凭据
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(body) != 2 {
		t.Fatalf("body = %v, want exactly initialized and registration_mode", body)
	}
	if body["initialized"] != false {
		t.Fatalf("initialized = %v, want false on an empty store", body["initialized"])
	}
	if body["registration_mode"] != "open" {
		t.Fatalf("registration_mode = %v, want open", body["registration_mode"])
	}
}

func TestAuthMethodsInitializedAfterUserCreated(t *testing.T) {
	env := newTestEnvWithAuth(t, time.Second, AuthConfig{SessionTTL: time.Hour, RegistrationMode: "closed"})
	createTestUser(t, env, "a@example.com", testLoginPassword, "user", "active")
	rec := env.doNoPrincipal(http.MethodGet, "/api/auth/methods", "")
	var body struct {
		Initialized      bool   `json:"initialized"`
		RegistrationMode string `json:"registration_mode"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !body.Initialized || body.RegistrationMode != "closed" {
		t.Fatalf("body = %+v, want initialized=true mode=closed", body)
	}
}

func TestBootstrapEndpointRemoved(t *testing.T) {
	env := newTestEnvWithAuth(t, time.Second, AuthConfig{SessionTTL: time.Hour, RegistrationMode: "open"})
	if rec := env.do(http.MethodPost, "/api/auth/bootstrap",
		`{"token":"x","email":"a","password":"password123"}`); rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

// TestRegisterModes 覆盖 open / closed 与未知模式的注册策略。
func TestRegisterModes(t *testing.T) {
	t.Run("closed", func(t *testing.T) {
		env := newTestEnvWithAuth(t, time.Second, AuthConfig{SessionTTL: time.Hour, RegistrationMode: "closed"})

		rec := env.do(http.MethodPost, "/api/auth/register",
			`{"email":"new@example.com","password":"secret-password"}`)
		requireErrorCode(t, rec, http.StatusForbidden, "registration_closed")
	})

	t.Run("open registers once and issues a session", func(t *testing.T) {
		env := newTestEnvWithAuth(t, time.Second, AuthConfig{SessionTTL: time.Hour, RegistrationMode: "open"})

		rec := env.do(http.MethodPost, "/api/auth/register",
			`{"email":"New@Example.com","password":"secret-password"}`)
		requireStatus(t, rec, http.StatusOK)

		body := decodeBody[authBody](t, rec)
		if body.User == nil || body.User.Role != "user" || body.User.Status != "active" {
			t.Fatalf("register user = %+v, want an active user", body.User)
		}
		if body.User.Email != "new@example.com" {
			t.Fatalf("register email = %q, want the normalized form", body.User.Email)
		}
		if cookie := sessionCookieFrom(t, rec); cookie == nil {
			t.Fatal("register did not issue a session cookie")
		}
		if body.Token == "" {
			t.Fatal("register did not return a session token")
		}
	})

	t.Run("empty mode defaults to open", func(t *testing.T) {
		env := newTestEnvWithAuth(t, time.Second, AuthConfig{SessionTTL: time.Hour})

		rec := env.do(http.MethodPost, "/api/auth/register",
			`{"email":"new@example.com","password":"secret-password"}`)
		requireStatus(t, rec, http.StatusOK)
	})

	t.Run("unknown mode fails closed", func(t *testing.T) {
		// 配置写错（例如旧部署残留的 invite）必须拒绝注册，不能静默降级成 open。
		env := newTestEnvWithAuth(t, time.Second, AuthConfig{SessionTTL: time.Hour, RegistrationMode: "invite"})

		rec := env.do(http.MethodPost, "/api/auth/register",
			`{"email":"new@example.com","password":"secret-password"}`)
		requireErrorCode(t, rec, http.StatusForbidden, "registration_closed")
	})
}

func TestRegisterOpenModeNeedsNoInviteCode(t *testing.T) {
	env := newTestEnvWithAuth(t, time.Second, AuthConfig{SessionTTL: time.Hour, RegistrationMode: "open"})
	rec := env.do(http.MethodPost, "/api/auth/register", `{"email":"a@example.com","password":"password123"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	var body authBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Token == "" {
		t.Fatal("register must return a session token")
	}
}

// TestRegisterOpenModeAllowsAdditionalUser 校验已存在账号时开放注册仍能创建新普通账号。
func TestRegisterOpenModeAllowsAdditionalUser(t *testing.T) {
	env := newTestEnvWithAuth(t, time.Second, AuthConfig{SessionTTL: time.Hour, RegistrationMode: "open"})
	createTestUser(t, env, "first@example.com", testLoginPassword, "admin", "active")

	rec := env.do(http.MethodPost, "/api/auth/register",
		`{"email":"second@example.com","password":"secret-password"}`)
	requireStatus(t, rec, http.StatusOK)
	var body authBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.User == nil || body.User.Email != "second@example.com" || body.User.Role != "user" || body.User.Status != "active" {
		t.Fatalf("registered user = %+v, want active user", body.User)
	}
	if body.Token == "" {
		t.Fatal("register must return a session token")
	}
	if _, ok, err := env.store.SessionByTokenHash(context.Background(), authn.HashToken(body.Token)); err != nil || !ok {
		t.Fatalf("registered session found=%v, err=%v", ok, err)
	}
}

func TestRegisterClosedModeForbidden(t *testing.T) {
	env := newTestEnvWithAuth(t, time.Second, AuthConfig{SessionTTL: time.Hour, RegistrationMode: "closed"})
	if rec := env.do(http.MethodPost, "/api/auth/register", `{"email":"a@example.com","password":"password123"}`); rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}
}

func TestRegisterRateLimitedBySourceIP(t *testing.T) {
	env := newTestEnvWithAuth(t, time.Second, AuthConfig{SessionTTL: time.Hour, RegistrationMode: "open"})
	for i := 0; i < registerAttemptsPerIP; i++ {
		body := fmt.Sprintf(`{"email":"u%d@example.com","password":"password123"}`, i)
		if rec := env.do(http.MethodPost, "/api/auth/register", body); rec.Code != http.StatusOK {
			t.Fatalf("attempt %d status = %d, want 200; body=%s", i+1, rec.Code, rec.Body.String())
		}
	}
	rec := env.do(http.MethodPost, "/api/auth/register", `{"email":"last@example.com","password":"password123"}`)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429", rec.Code)
	}
	if got := rec.Header().Get("Retry-After"); got != "60" {
		t.Fatalf("Retry-After = %q, want 60", got)
	}
	// 换一个来源 IP 不受影响：限流的键是 RemoteAddr 的主机。
	if rec := env.serveWith("203.0.113.9:5555", "", http.MethodPost, "/api/auth/register",
		`{"email":"other@example.com","password":"password123"}`); rec.Code != http.StatusOK {
		t.Fatalf("different IP status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
}

// TestRegisterRejectsDuplicateEmail 校验开放注册下重复邮箱得到 409。
func TestRegisterRejectsDuplicateEmail(t *testing.T) {
	env := newTestEnvWithAuth(t, time.Second, AuthConfig{SessionTTL: time.Hour, RegistrationMode: "open"})
	createTestUser(t, env, "taken@example.com", testLoginPassword, "user", "active")

	rec := env.do(http.MethodPost, "/api/auth/register",
		`{"email":"taken@example.com","password":"secret-password"}`)
	requireErrorCode(t, rec, http.StatusConflict, "email_taken")
}

// TestRegisterValidatesInputBeforeTouchingStore 校验坏输入不会创建账号。
func TestRegisterValidatesInputBeforeTouchingStore(t *testing.T) {
	env := newTestEnvWithAuth(t, time.Second, AuthConfig{SessionTTL: time.Hour, RegistrationMode: "open"})

	blankEmail := env.do(http.MethodPost, "/api/auth/register", `{"email":" ","password":"secret-password"}`)
	requireErrorCode(t, blankEmail, http.StatusBadRequest, "invalid_request")

	shortPassword := env.do(http.MethodPost, "/api/auth/register", `{"email":"new@example.com","password":"short"}`)
	requireErrorCode(t, shortPassword, http.StatusBadRequest, "invalid_request")

	count, err := env.store.CountUsers(context.Background())
	if err != nil || count != 0 {
		t.Fatalf("CountUsers = %d, %v; want 0 after rejected input", count, err)
	}
}

// TestLogoutDeletesOnlyTheCurrentSession 校验登出精确吊销当前会话并清 cookie。
func TestLogoutDeletesOnlyTheCurrentSession(t *testing.T) {
	env := newTestEnv(t, time.Second)
	user := createTestUser(t, env, "a@b.c", testLoginPassword, "admin", "active")

	login := env.do(http.MethodPost, "/api/auth/login",
		`{"email":"a@b.c","password":"`+testLoginPassword+`"}`)
	requireStatus(t, login, http.StatusOK)
	cookie := sessionCookieFrom(t, login)
	if cookie == nil {
		t.Fatal("no session cookie from login")
	}
	principal := resolvePrincipal(t, env, cookie)

	// 另一台设备的会话必须保留，登出不是「踢掉所有设备」。
	otherRaw, otherHash, err := authn.NewToken()
	if err != nil || otherRaw == "" {
		t.Fatalf("new token: %v", err)
	}
	if _, err := env.store.CreateSession(context.Background(), user.ID, otherHash, "other-device", time.Hour); err != nil {
		t.Fatalf("create other session: %v", err)
	}

	rec := env.doAs(principal, http.MethodPost, "/api/auth/logout", "")
	requireStatus(t, rec, http.StatusNoContent)
	if rec.Body.Len() != 0 {
		t.Fatalf("logout body = %q, want empty", rec.Body.String())
	}

	if _, ok, err := env.store.SessionByTokenHash(context.Background(), authn.HashToken(cookie.Value)); err != nil || ok {
		t.Fatalf("current session still valid = %v, %v", ok, err)
	}
	if _, ok, err := env.store.SessionByTokenHash(context.Background(), otherHash); err != nil || !ok {
		t.Fatalf("other session was deleted = %v, %v", ok, err)
	}

	cleared := sessionCookieFrom(t, rec)
	if cleared == nil {
		t.Fatal("logout did not clear the session cookie")
	}
	if cleared.MaxAge >= 0 && cleared.Value != "" {
		t.Fatalf("cookie = %+v, want an expired cookie", cleared)
	}
}

// TestLogoutForLocalPrincipalKeepsSessions 校验本机直通没有会话可删，
// 只负责清掉浏览器里可能残留的 cookie。
func TestLogoutForLocalPrincipalKeepsSessions(t *testing.T) {
	env := newTestEnv(t, time.Second)
	user := createTestUser(t, env, "a@b.c", testLoginPassword, "admin", "active")
	_, hash, err := authn.NewToken()
	if err != nil {
		t.Fatalf("new token: %v", err)
	}
	if _, err := env.store.CreateSession(context.Background(), user.ID, hash, "test", time.Hour); err != nil {
		t.Fatalf("create session: %v", err)
	}

	rec := env.doAs(authz.Principal{Kind: authz.KindLocal}, http.MethodPost, "/api/auth/logout", "")
	requireStatus(t, rec, http.StatusNoContent)
	if _, ok, err := env.store.SessionByTokenHash(context.Background(), hash); err != nil || !ok {
		t.Fatalf("local logout deleted a session = %v, %v", ok, err)
	}
	if cleared := sessionCookieFrom(t, rec); cleared == nil {
		t.Fatal("logout did not clear the session cookie")
	}
}

// TestLogoutAliases 覆盖两个登出路径：任务书的 POST /api/auth/logout 与设计
// §8 的 DELETE /api/auth/session，二者必须都能吊销当前会话并清 cookie。
func TestLogoutAliases(t *testing.T) {
	paths := []struct {
		method string
		path   string
	}{
		{method: http.MethodPost, path: "/api/auth/logout"},
		{method: http.MethodDelete, path: "/api/auth/session"},
	}

	for _, tc := range paths {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			env := newTestEnv(t, time.Second)
			createTestUser(t, env, "a@b.c", testLoginPassword, "admin", "active")

			login := env.do(http.MethodPost, "/api/auth/login",
				`{"email":"a@b.c","password":"`+testLoginPassword+`"}`)
			requireStatus(t, login, http.StatusOK)
			cookie := sessionCookieFrom(t, login)
			if cookie == nil {
				t.Fatal("no session cookie from login")
			}
			principal := resolvePrincipal(t, env, cookie)

			rec := env.doAs(principal, tc.method, tc.path, "")
			requireStatus(t, rec, http.StatusNoContent)
			if cleared := sessionCookieFrom(t, rec); cleared == nil {
				t.Fatal("logout did not clear the session cookie")
			}
			if _, ok, err := env.store.SessionByTokenHash(context.Background(), authn.HashToken(cookie.Value)); err != nil || ok {
				t.Fatalf("session still valid = %v, %v", ok, err)
			}
		})
	}
}

// TestRequireUserRejectsMissingPrincipal 固化防御路径：没有经过中间件的请求
// 不能因为「读不到身份」被当成匿名放行。
func TestRequireUserRejectsMissingPrincipal(t *testing.T) {
	env := newTestEnv(t, time.Second)

	rec := env.doNoPrincipal(http.MethodPost, "/api/auth/logout", "")
	requireErrorCode(t, rec, http.StatusUnauthorized, "unauthorized")
}

// TestMeReturnsUserOrKind 覆盖 /api/me 对三种身份的输出。
func TestMeReturnsUserOrKind(t *testing.T) {
	env := newTestEnv(t, time.Second)
	user := createTestUser(t, env, "a@b.c", testLoginPassword, "admin", "active")

	t.Run("user", func(t *testing.T) {
		login := env.do(http.MethodPost, "/api/auth/login",
			`{"email":"a@b.c","password":"`+testLoginPassword+`"}`)
		requireStatus(t, login, http.StatusOK)
		principal := resolvePrincipal(t, env, sessionCookieFrom(t, login))

		rec := env.doAs(principal, http.MethodGet, "/api/me", "")
		requireStatus(t, rec, http.StatusOK)

		body := decodeBody[meBody](t, rec)
		if body.Kind != authz.KindUser || body.Role != "admin" {
			t.Fatalf("me = %+v, want a user principal with the admin role", body)
		}
		if body.User == nil || body.User.ID != user.ID || body.User.Email != "a@b.c" ||
			body.User.Role != "admin" || body.User.Status != "active" {
			t.Fatalf("me user = %+v", body.User)
		}
		if strings.Contains(rec.Body.String(), user.PasswordHash) {
			t.Fatal("/api/me leaked the password hash")
		}
	})

	for _, kind := range []string{authz.KindLocal, authz.KindAdminToken} {
		t.Run(kind, func(t *testing.T) {
			rec := env.doAs(authz.Principal{Kind: kind}, http.MethodGet, "/api/me", "")
			requireStatus(t, rec, http.StatusOK)

			body := decodeBody[meBody](t, rec)
			if body.Kind != kind || body.Role != "admin" {
				t.Fatalf("me = %+v, want kind %s role admin", body, kind)
			}
			if body.User != nil {
				t.Fatalf("me user = %+v, want null", body.User)
			}
			if !strings.Contains(rec.Body.String(), `"user":null`) {
				t.Fatalf("body = %q, want user null", rec.Body.String())
			}
		})
	}

	t.Run("deleted user", func(t *testing.T) {
		rec := env.doAs(authz.Principal{Kind: authz.KindUser, UserID: "missing", Role: "user"},
			http.MethodGet, "/api/me", "")
		requireErrorCode(t, rec, http.StatusUnauthorized, "unauthorized")
	})

	t.Run("no principal", func(t *testing.T) {
		rec := env.doNoPrincipal(http.MethodGet, "/api/me", "")
		requireErrorCode(t, rec, http.StatusUnauthorized, "unauthorized")
	})
}

// sessionTokenFrom 取响应里的会话 cookie 值：手机端把同一个值当 Bearer 用。
func sessionTokenFrom(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()

	cookie := sessionCookieFrom(t, rec)
	if cookie == nil {
		t.Fatal("response must set a session cookie")
	}
	return cookie.Value
}

// loginSession 用密码换一条新会话（模拟另一台设备）。
func loginSession(t *testing.T, env *testEnv, email, password string) string {
	t.Helper()

	body := fmt.Sprintf(`{"email":%q,"password":%q}`, email, password)
	rec := env.do(http.MethodPost, "/api/auth/login", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("login %q: status = %d; body=%s", email, rec.Code, rec.Body.String())
	}
	return sessionTokenFrom(t, rec)
}

// userForToken 用会话令牌解析出真实 principal，供 doAs 注入。
//
// 不走 env.do 是因为 withDefaultPrincipal 会把无身份请求补成本机管理员，
// 那样改密码永远不会拿到 401。
func userForToken(t *testing.T, env *testEnv, token string) authz.Principal {
	t.Helper()

	req := httptest.NewRequest(http.MethodGet, "/api/me", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	principal, ok, err := env.resolver.Resolve(req)
	if err != nil || !ok || principal.Kind != authz.KindUser {
		t.Fatalf("resolve token: principal=%+v ok=%v err=%v", principal, ok, err)
	}
	return principal
}

// createUserWithPassword 直接落一个可登录账号，跳过注册限流。
func createUserWithPassword(t *testing.T, env *testEnv, email, password string) store.User {
	t.Helper()

	hash, err := authn.HashPassword(password)
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}
	user, err := env.store.CreateUser(context.Background(), store.User{
		Email: email, PasswordHash: hash, Role: "user", Status: "active",
	})
	if err != nil {
		t.Fatalf("create user %q: %v", email, err)
	}
	return user
}

func TestChangePasswordRequiresCurrentPassword(t *testing.T) {
	env := newTestEnvWithAuth(t, time.Second, AuthConfig{SessionTTL: time.Hour, RegistrationMode: "open"})
	createUserWithPassword(t, env, "a@example.com", "password123")
	token := loginSession(t, env, "a@example.com", "password123")

	rec := env.doAs(userForToken(t, env, token), http.MethodPost, "/api/auth/password",
		`{"current_password":"wrong-password","new_password":"newpassword1"}`)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401; body=%s", rec.Code, rec.Body.String())
	}
}

func TestChangePasswordRotatesAndKeepsCurrentSession(t *testing.T) {
	env := newTestEnvWithAuth(t, time.Second, AuthConfig{SessionTTL: time.Hour, RegistrationMode: "open"})
	createUserWithPassword(t, env, "a@example.com", "password123")
	tokenA := loginSession(t, env, "a@example.com", "password123")
	tokenB := loginSession(t, env, "a@example.com", "password123") // 第二台设备

	rec := env.doAs(userForToken(t, env, tokenA), http.MethodPost, "/api/auth/password",
		`{"current_password":"password123","new_password":"newpassword1"}`)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204; body=%s", rec.Code, rec.Body.String())
	}

	// 当前会话保留，其他会话被吊销：直接看会话表，比再打一次接口更接近事实。
	if _, ok, err := env.store.SessionByTokenHash(context.Background(), authn.HashToken(tokenA)); err != nil || !ok {
		t.Fatalf("current session survived: ok=%v err=%v", ok, err)
	}
	if _, ok, _ := env.store.SessionByTokenHash(context.Background(), authn.HashToken(tokenB)); ok {
		t.Fatal("other session must be revoked")
	}
	// 新密码可登录，旧密码失效。
	if rec := env.do(http.MethodPost, "/api/auth/login", `{"email":"a@example.com","password":"newpassword1"}`); rec.Code != http.StatusOK {
		t.Fatalf("login with new password = %d, want 200", rec.Code)
	}
	if rec := env.do(http.MethodPost, "/api/auth/login", `{"email":"a@example.com","password":"password123"}`); rec.Code != http.StatusUnauthorized {
		t.Fatalf("login with old password = %d, want 401", rec.Code)
	}
}

func TestChangePasswordRejectsShortPassword(t *testing.T) {
	env := newTestEnvWithAuth(t, time.Second, AuthConfig{SessionTTL: time.Hour, RegistrationMode: "open"})
	createUserWithPassword(t, env, "a@example.com", "password123")
	token := loginSession(t, env, "a@example.com", "password123")
	if rec := env.doAs(userForToken(t, env, token), http.MethodPost, "/api/auth/password",
		`{"current_password":"password123","new_password":"short"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
}
