package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/insmtx/lework/backend/internal/controlplane/bootstrap"
	controlplaneconfig "github.com/insmtx/lework/backend/internal/controlplane/config"
	"github.com/insmtx/lework/backend/internal/controlplane/store"
)

// TestOpenControlPlaneLocalServesHealthz 覆盖本地模式装配：不连 NATS/PostgreSQL，
// 只用 SQLite 与进程内总线也要能构造出可服务的控制面。
func TestOpenControlPlaneLocalServesHealthz(t *testing.T) {
	cfg := controlplaneconfig.Default()
	cfg.Local = true
	cfg.EnrollmentToken = "local-test-token-123"
	cfg.ListenAddr = "127.0.0.1:0"
	cfg.DBPath = filepath.Join(t.TempDir(), "controlplane.db")

	rt, err := openControlPlane(cfg)
	if err != nil {
		t.Fatalf("openControlPlane: %v", err)
	}
	t.Cleanup(func() { _ = rt.Close() })

	rec := httptest.NewRecorder()
	rt.srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("healthz = %d", rec.Code)
	}

	// 本地模式也必须引导默认管理员：回环请求会落到这个账号，没有它，
	// 认领节点、改密、注册设备等需要账号的接口都会 403 user_required。
	st, err := store.Open(cfg.DBPath)
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	admin, found, err := st.FirstAdminUser(context.Background())
	if err != nil {
		t.Fatalf("FirstAdminUser: %v", err)
	}
	if !found || admin.Email != bootstrap.DefaultAdminEmail {
		t.Fatalf("admin = %+v, found = %v; want the bootstrapped %q", admin, found, bootstrap.DefaultAdminEmail)
	}
}

// TestOpenControlPlaneLocalRequiresDBPath 保证本地模式缺少数据库路径时直接报错，
// 而不是静默退回某个默认文件或集群依赖。
func TestOpenControlPlaneLocalRequiresDBPath(t *testing.T) {
	cfg := controlplaneconfig.Default()
	cfg.Local = true
	cfg.EnrollmentToken = "local-test-token-123"
	cfg.DBPath = ""
	if _, err := openControlPlane(cfg); err == nil || !strings.Contains(err.Error(), "db path") {
		t.Fatalf("err = %v, want a db path error", err)
	}
}
