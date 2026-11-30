package schedule

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/insmtx/lework/backend/internal/controlplane/store"
)

func openTestStore(t *testing.T) *store.Store {
	t.Helper()

	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("Open() failed: %v", err)
	}
	t.Cleanup(func() {
		if err := st.Close(); err != nil {
			t.Errorf("Close() failed: %v", err)
		}
	})
	return st
}

func addOnlineNode(t *testing.T, st *store.Store, name string, lastSeen time.Time) store.Node {
	t.Helper()

	ctx := context.Background()
	n, err := st.UpsertLegacyNode(ctx, store.Node{Name: name})
	if err != nil {
		t.Fatalf("upsert node %q: %v", name, err)
	}
	if err := st.TouchNode(ctx, n.ID, lastSeen); err != nil {
		t.Fatalf("touch node %q: %v", name, err)
	}
	return n
}

func addProjectIndex(t *testing.T, st *store.Store, key, nodeID, canonical string) {
	t.Helper()

	err := st.UpsertProjectIndex(context.Background(), []store.ProjectIndex{{
		ProjectKey: key,
		NodeID:     nodeID,
		Canonical:  canonical,
		LastSeen:   time.Now(),
	}})
	if err != nil {
		t.Fatalf("upsert project index %q: %v", key, err)
	}
}

type routerCall struct {
	NodeID string
	Method string
}

// fakeRouter 按 method 返回测试配置的结果并记录每次调用，用于断言调度器
// 是否真的访问了节点。
type fakeRouter struct {
	mu      sync.Mutex
	results map[string]any
	calls   []routerCall
}

func (r *fakeRouter) Request(_ context.Context, nodeID, method string, _ json.RawMessage) (json.RawMessage, error) {
	r.mu.Lock()
	r.calls = append(r.calls, routerCall{NodeID: nodeID, Method: method})
	r.mu.Unlock()

	v, ok := r.results[method]
	if !ok {
		return nil, fmt.Errorf("fakeRouter: no result for %q", method)
	}
	return json.Marshal(v)
}

func (r *fakeRouter) called() []routerCall {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]routerCall(nil), r.calls...)
}

func TestResolveTargetPrefersPrimaryNode(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	now := time.Now()
	n1 := addOnlineNode(t, st, "a", now)
	n2 := addOnlineNode(t, st, "b", now)
	addProjectIndex(t, st, "p1", n1.ID, "/work/n1")
	addProjectIndex(t, st, "p1", n2.ID, "/work/n2")
	if err := st.SetProjectPrimaryNodeFor(ctx, "", "p1", n2.ID); err != nil {
		t.Fatalf("set primary: %v", err)
	}
	router := &fakeRouter{}
	e := NewExecutor(st, router, Config{Now: func() time.Time { return now }, HeartbeatTimeout: time.Minute})
	got, err := e.resolveTarget(ctx, store.Schedule{ProjectKey: "p1"})
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if got.NodeID != n2.ID || got.Directory != "/work/n2" {
		t.Fatalf("target = %+v", got)
	}
	// 索引已有在线候选时不应访问节点。
	if calls := router.called(); len(calls) != 0 {
		t.Fatalf("router calls = %+v, want none", calls)
	}
}

func TestResolveTargetSkipsOfflinePrimary(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	now := time.Now()
	offline := addOnlineNode(t, st, "a", now.Add(-2*time.Minute))
	online := addOnlineNode(t, st, "b", now)
	addProjectIndex(t, st, "p1", offline.ID, "/work/a")
	addProjectIndex(t, st, "p1", online.ID, "/work/b")
	if err := st.SetProjectPrimaryNodeFor(ctx, "", "p1", offline.ID); err != nil {
		t.Fatalf("set primary: %v", err)
	}
	e := NewExecutor(st, &fakeRouter{}, Config{Now: func() time.Time { return now }, HeartbeatTimeout: time.Minute})
	got, err := e.resolveTarget(ctx, store.Schedule{ProjectKey: "p1"})
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if got.NodeID != online.ID || got.Directory != "/work/b" {
		t.Fatalf("target = %+v, want online node", got)
	}
}

func TestResolveTargetFallsBackToProjectList(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	now := time.Now()
	n1 := addOnlineNode(t, st, "a", now)
	router := &fakeRouter{results: map[string]any{
		"project.list": []map[string]string{{"id": "p1", "canonical": "/live/p1"}},
	}}
	e := NewExecutor(st, router, Config{Now: func() time.Time { return now }, HeartbeatTimeout: time.Minute})
	got, err := e.resolveTarget(ctx, store.Schedule{ProjectKey: "p1"})
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if got.NodeID != n1.ID || got.Directory != "/live/p1" {
		t.Fatalf("target = %+v", got)
	}
	if calls := router.called(); len(calls) != 1 || calls[0].Method != "project.list" || calls[0].NodeID != n1.ID {
		t.Fatalf("router calls = %+v, want one project.list on %q", calls, n1.ID)
	}
}

// TestResolveTargetHonorsNodeVisibility 固化「计划必须遵守节点可见性」：不可见
// 节点即使在线、即使被设为主节点，也不能成为目标。
func TestResolveTargetHonorsNodeVisibility(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	now := time.Now()
	n1 := addOnlineNode(t, st, "a", now)
	n2 := addOnlineNode(t, st, "b", now)
	addProjectIndex(t, st, "p1", n1.ID, "/work/a")
	addProjectIndex(t, st, "p1", n2.ID, "/work/b")
	if err := st.AddNodeMember(ctx, store.NodeMember{NodeID: n1.ID, UserID: "u1", Role: store.NodeRoleOwner}); err != nil {
		t.Fatalf("add member of n1: %v", err)
	}
	if err := st.AddNodeMember(ctx, store.NodeMember{NodeID: n2.ID, UserID: "u2", Role: store.NodeRoleOwner}); err != nil {
		t.Fatalf("add member of n2: %v", err)
	}
	// 主节点指向 u1 不可见的 n2：可见性必须压过主节点偏好。
	if err := st.SetProjectPrimaryNodeFor(ctx, "u1", "p1", n2.ID); err != nil {
		t.Fatalf("set primary: %v", err)
	}
	e := NewExecutor(st, &fakeRouter{}, Config{Now: func() time.Time { return now }, HeartbeatTimeout: time.Minute})
	got, err := e.resolveTarget(ctx, store.Schedule{ProjectKey: "p1", UserID: "u1"})
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if got.NodeID != n1.ID || got.Directory != "/work/a" {
		t.Fatalf("target = %+v, want visible node %q", got, n1.ID)
	}
}

func TestResolveTargetNoOnlineNode(t *testing.T) {
	st := openTestStore(t)
	now := time.Now()
	addOnlineNode(t, st, "a", now.Add(-2*time.Minute))
	e := NewExecutor(st, &fakeRouter{}, Config{Now: func() time.Time { return now }, HeartbeatTimeout: time.Minute})
	if _, err := e.resolveTarget(context.Background(), store.Schedule{ProjectKey: "p1"}); !errors.Is(err, ErrNoTarget) {
		t.Fatalf("err = %v, want ErrNoTarget", err)
	}
}
