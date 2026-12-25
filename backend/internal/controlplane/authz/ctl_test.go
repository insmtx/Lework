package authz_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/insmtx/lework/backend/internal/controlplane/authn"
	"github.com/insmtx/lework/backend/internal/controlplane/authz"
	"github.com/insmtx/lework/backend/internal/controlplane/store"
)

func TestCtlAllowedIsDefaultDeny(t *testing.T) {
	p := authz.Principal{Kind: authz.KindNode, NodeID: "n1", UserID: "u1"}
	if p.IsAdmin() {
		t.Fatal("node principal must never be admin")
	}
	// 即使误填管理员角色，节点身份也不能借此提权。
	if (authz.Principal{Kind: authz.KindNode, Role: "admin"}).IsAdmin() {
		t.Fatal("node principal with admin role must still be denied")
	}
	for _, op := range []authz.CtlOp{authz.CtlNodeWrite, authz.CtlDeviceWrite, authz.CtlAdmin} {
		if authz.CtlAllowed(p, op) {
			t.Fatalf("%s must be denied", op)
		}
	}
	for _, op := range []authz.CtlOp{authz.CtlNodeRead, authz.CtlProjectRead, authz.CtlProjectWrite, authz.CtlTaskRead, authz.CtlScheduleRead, authz.CtlScheduleWrite, authz.CtlScheduleRun} {
		if !authz.CtlAllowed(p, op) {
			t.Fatalf("%s must be allowed", op)
		}
	}
	if authz.CtlAllowed(authz.Principal{Kind: "something_new"}, authz.CtlScheduleRead) {
		t.Fatal("unknown principal must be denied")
	}
	// 没有 node id 的节点身份不能获得任何作用域，避免空值退化成通配。
	if authz.CtlAllowed(authz.Principal{Kind: authz.KindNode}, authz.CtlNodeRead) {
		t.Fatal("node principal without node id must be denied")
	}
}

// TestResolveNodeCredentialMapsOwner 固化节点凭证到 Principal 的映射：认证主体
// 是节点自身，可操作账号是 owner；未认领节点必须显式报 ErrNodeUnclaimed，
// 未知凭证按「未认证」返回而不是错误。
func TestResolveNodeCredentialMapsOwner(t *testing.T) {
	st := newTestStore(t)
	n, err := st.UpsertLegacyNode(ctx, store.Node{Name: "n1"})
	if err != nil {
		t.Fatalf("upsert node: %v", err)
	}
	raw, hash, err := authn.NewToken()
	if err != nil {
		t.Fatalf("token: %v", err)
	}
	if err := st.SetNodeCredential(ctx, n.ID, hash); err != nil {
		t.Fatalf("set credential: %v", err)
	}

	// 有凭证但没有 owner 行：必须报未认领，而不是当成匿名或 member。
	if _, ok, err := authz.ResolveNodeCredential(ctx, st, raw); ok || !errors.Is(err, authz.ErrNodeUnclaimed) {
		t.Fatalf("unclaimed = %v, %v; want ErrNodeUnclaimed", ok, err)
	}

	if err := st.AddNodeMember(ctx, store.NodeMember{
		NodeID: n.ID, UserID: "u_owner", Role: store.NodeRoleOwner,
	}); err != nil {
		t.Fatalf("add owner: %v", err)
	}

	p, ok, err := authz.ResolveNodeCredential(ctx, st, raw)
	if err != nil || !ok {
		t.Fatalf("resolve = %v, %v", ok, err)
	}
	if p.Kind != authz.KindNode || p.NodeID != n.ID || p.UserID != "u_owner" {
		t.Fatalf("principal = %+v", p)
	}

	// 未知凭证与空凭证都是未认证，不能报错。
	if _, ok, err := authz.ResolveNodeCredential(ctx, st, "unknown"); err != nil || ok {
		t.Fatalf("unknown credential = %v, %v", ok, err)
	}
	if _, ok, err := authz.ResolveNodeCredential(ctx, st, ""); err != nil || ok {
		t.Fatalf("empty credential = %v, %v", ok, err)
	}
	// 缺少存储属于配置错误，必须报错而不是放行。
	if _, ok, err := authz.ResolveNodeCredential(ctx, nil, raw); err == nil || ok {
		t.Fatalf("nil store = %v, %v; want error", ok, err)
	}
}

// TestResolverIgnoresNodeCredential 钉住浏览器认证不接受节点凭证：节点身份只在
// ctl 路由单独解析，不能让 node credential 变成通用会话。
func TestResolverIgnoresNodeCredential(t *testing.T) {
	st := newTestStore(t)
	node, err := st.UpsertLegacyNode(ctx, store.Node{Name: "n1"})
	if err != nil {
		t.Fatalf("upsert node: %v", err)
	}
	raw, hash, err := authn.NewToken()
	if err != nil {
		t.Fatalf("token: %v", err)
	}
	if err := st.SetNodeCredential(ctx, node.ID, hash); err != nil {
		t.Fatalf("set credential: %v", err)
	}
	if err := st.AddNodeMember(ctx, store.NodeMember{
		NodeID: node.ID, UserID: "u_owner", Role: store.NodeRoleOwner,
	}); err != nil {
		t.Fatalf("add owner: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/schedules", nil)
	req.Header.Set("Authorization", "Bearer "+raw)
	if _, ok, err := (authz.Resolver{Store: st}).Resolve(req); err != nil || ok {
		t.Fatalf("node credential resolved as ok=%v err=%v; want rejected", ok, err)
	}
}
