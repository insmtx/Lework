package engine

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/insmtx/lework/backend/internal/agentd/opencode"
)

// fakeSource 是本测试专用的最小 EventSource，避免为测试引入生产代码。
type fakeSource struct {
	ch  chan opencode.Event
	err error
}

func (f *fakeSource) SubscribeEvents(context.Context) (<-chan opencode.Event, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.ch, nil
}

func receive(t *testing.T, ch <-chan opencode.Event) opencode.Event {
	t.Helper()
	select {
	case ev, ok := <-ch:
		if !ok {
			t.Fatal("合并通道意外关闭")
		}
		return ev
	case <-time.After(2 * time.Second):
		t.Fatal("等待事件超时")
		return opencode.Event{}
	}
}

func expectClosed(t *testing.T, ch <-chan opencode.Event) {
	t.Helper()
	select {
	case _, ok := <-ch:
		if ok {
			t.Fatal("合并通道应已关闭")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("合并通道未关闭")
	}
}

func TestMergerMergesEvents(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	a := &fakeSource{ch: make(chan opencode.Event, 1)}
	b := &fakeSource{ch: make(chan opencode.Event, 1)}
	a.ch <- opencode.Event{Type: "a"}
	b.ch <- opencode.Event{Type: "b"}

	out, err := NewMerger(a, b).SubscribeEvents(ctx)
	if err != nil {
		t.Fatalf("SubscribeEvents: %v", err)
	}

	got := map[string]bool{}
	for i := 0; i < 2; i++ {
		got[receive(t, out).Type] = true
	}
	if !got["a"] || !got["b"] {
		t.Fatalf("合并后事件 = %v，期望包含 a 与 b", got)
	}
}

func TestMergerToleratesSourceError(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	good := &fakeSource{ch: make(chan opencode.Event, 1)}
	good.ch <- opencode.Event{Type: "ok"}
	bad := &fakeSource{err: errors.New("boom")}

	out, err := NewMerger(good, bad).SubscribeEvents(ctx)
	if err != nil {
		t.Fatalf("次要源失败不应导致整体失败: %v", err)
	}
	if ev := receive(t, out); ev.Type != "ok" {
		t.Fatalf("事件 = %q，期望 ok", ev.Type)
	}
}

// TestMergerPrimaryFailureReturnsError 固化 OpenCode 重启后的恢复路径：主源
// 订阅失败必须让 runner 重连重试，不能被次要引擎的事件流长期顶替。
func TestMergerPrimaryFailureReturnsError(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	out, err := NewMerger(
		&fakeSource{err: errors.New("opencode down")},
		&fakeSource{ch: make(chan opencode.Event)},
	).SubscribeEvents(ctx)
	if err == nil {
		t.Fatal("主事件源失败时应返回错误")
	}
	if out != nil {
		t.Fatal("主事件源失败时不应返回通道")
	}
}

func TestMergerAllSourcesFail(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	out, err := NewMerger(
		&fakeSource{err: errors.New("a")},
		&fakeSource{err: errors.New("b")},
	).SubscribeEvents(ctx)
	if err == nil {
		t.Fatal("全部源失败时应返回错误")
	}
	if out != nil {
		t.Fatal("失败时不应返回通道")
	}
}

func TestMergerKeepsMergingWhenNonPrimaryCloses(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	a := &fakeSource{ch: make(chan opencode.Event, 1)}
	b := &fakeSource{ch: make(chan opencode.Event)}

	out, err := NewMerger(a, b).SubscribeEvents(ctx)
	if err != nil {
		t.Fatalf("SubscribeEvents: %v", err)
	}
	close(b.ch)
	a.ch <- opencode.Event{Type: "a"}
	if ev := receive(t, out); ev.Type != "a" {
		t.Fatalf("事件 = %q，期望 a", ev.Type)
	}
	select {
	case _, ok := <-out:
		if !ok {
			t.Fatal("非主事件源关闭不应关闭合并通道")
		}
	case <-time.After(100 * time.Millisecond):
	}
}

func TestMergerClosesWhenPrimaryCloses(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	a := &fakeSource{ch: make(chan opencode.Event)}
	b := &fakeSource{ch: make(chan opencode.Event)}

	out, err := NewMerger(a, b).SubscribeEvents(ctx)
	if err != nil {
		t.Fatalf("SubscribeEvents: %v", err)
	}
	close(a.ch)
	expectClosed(t, out)
}

func TestMergerClosesOnContextCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	a := &fakeSource{ch: make(chan opencode.Event)}
	b := &fakeSource{ch: make(chan opencode.Event)}

	out, err := NewMerger(a, b).SubscribeEvents(ctx)
	if err != nil {
		t.Fatalf("SubscribeEvents: %v", err)
	}
	cancel()
	expectClosed(t, out)
}
