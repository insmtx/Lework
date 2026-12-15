// Package sessionqueue 在控制面服务端派发会话排队消息。
//
// 队列必须活过手机锁屏、App 退出与控制面重启，因此触发逻辑不在客户端：
// 监听 session.execution.succeeded 事件自动发下一条，并用周期对账补上丢失
// 事件；失败或中断只暂停队列，等用户手动决定。自动派发必须拿到明确的成功
// 依据（succeeded 事件或可信 outcome），绝不把 idle 直接当成成功。
package sessionqueue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/ygpkg/yg-go/logs"

	"github.com/insmtx/lework/backend/internal/controlplane/event"
	"github.com/insmtx/lework/backend/internal/controlplane/store"
)

const (
	defaultRequestTimeout = 30 * time.Second
	defaultTick           = 30 * time.Second
	defaultStaleAfter     = 2 * time.Minute
	nudgeBuffer           = 64
	eventBuffer           = 64
)

// 浏览器接口需要区分的派发结果。
var (
	ErrNotFound = errors.New("sessionqueue: queued prompt not found")
	ErrNotHead  = errors.New("sessionqueue: queued prompt is not at the head")
	ErrBusy     = errors.New("sessionqueue: session is running")
	ErrConflict = errors.New("sessionqueue: queued prompt is no longer available")
)

// RequestRouter 向节点发起方法调用，由 controlplane/node.Router 满足。
type RequestRouter interface {
	Request(ctx context.Context, nodeID, method string, params json.RawMessage) (json.RawMessage, error)
}

// EventSource 是事件中心的订阅面。
type EventSource interface {
	Subscribe(buffer int) (<-chan event.Event, func())
}

// Config 是派发器的可调参数；零值由 NewDispatcher 回落到默认值。
type Config struct {
	RequestTimeout time.Duration
	Tick           time.Duration
	StaleAfter     time.Duration
	Now            func() time.Time
	Events         EventSource
}

type nudgeKind int

const (
	nudgeCheck nudgeKind = iota
	nudgeSucceeded
	nudgePause
)

type nudge struct {
	nodeID    string
	sessionID string
	kind      nudgeKind
}

// Dispatcher 监听会话结束事件并串行派发每个会话的队首消息。
type Dispatcher struct {
	st     *store.Store
	router RequestRouter
	cfg    Config

	nudges   chan nudge
	onChange func(ctx context.Context, nodeID, sessionID string)
}

// NewDispatcher 构造派发器并补全零值配置。
func NewDispatcher(st *store.Store, router RequestRouter, cfg Config) *Dispatcher {
	if cfg.RequestTimeout <= 0 {
		cfg.RequestTimeout = defaultRequestTimeout
	}
	if cfg.Tick <= 0 {
		cfg.Tick = defaultTick
	}
	if cfg.StaleAfter <= 0 {
		cfg.StaleAfter = defaultStaleAfter
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Dispatcher{
		st:     st,
		router: router,
		cfg:    cfg,
		nudges: make(chan nudge, nudgeBuffer),
	}
}

// SetOnChange 设置队列变化后的通知回调，由 API 层接到事件发布器。
func (d *Dispatcher) SetOnChange(fn func(ctx context.Context, nodeID, sessionID string)) {
	if d == nil {
		return
	}
	d.onChange = fn
}

// Enqueue 持久化一条排队消息并通知客户端刷新；是否立即发送由成功事件决定。
func (d *Dispatcher) Enqueue(ctx context.Context, item store.SessionQueuedPrompt) (store.SessionQueuedPrompt, error) {
	if d == nil {
		return store.SessionQueuedPrompt{}, errors.New("sessionqueue: dispatcher is unavailable")
	}
	created, err := d.st.EnqueueSessionPrompt(ctx, item)
	if err != nil {
		return store.SessionQueuedPrompt{}, err
	}
	d.notify(ctx, created.NodeID, created.SessionID)
	return created, nil
}

// List 返回会话尚未结束的排队项，按入队顺序排列。
func (d *Dispatcher) List(ctx context.Context, nodeID, sessionID string) ([]store.SessionQueuedPrompt, error) {
	if d == nil {
		return []store.SessionQueuedPrompt{}, nil
	}
	return d.st.ListActiveSessionPrompts(ctx, nodeID, sessionID)
}

// Cancel 取消一条尚未下发的排队项。
func (d *Dispatcher) Cancel(ctx context.Context, nodeID, sessionID, id string) error {
	if d == nil {
		return errors.New("sessionqueue: dispatcher is unavailable")
	}
	ok, err := d.st.CancelSessionPrompt(ctx, nodeID, sessionID, id)
	if err != nil {
		return err
	}
	if ok {
		d.notify(ctx, nodeID, sessionID)
		return nil
	}
	_, exists, err := d.st.GetSessionPrompt(ctx, nodeID, sessionID, id)
	if err != nil {
		return err
	}
	if !exists {
		return ErrNotFound
	}
	return ErrConflict
}

// Nudge 立即触发一次该会话的派发检查；非阻塞，满了丢最旧。
func (d *Dispatcher) Nudge(nodeID, sessionID string) {
	if d == nil || nodeID == "" || sessionID == "" {
		return
	}
	d.push(nudge{nodeID: nodeID, sessionID: sessionID, kind: nudgeCheck})
}

func (d *Dispatcher) push(n nudge) {
	select {
	case d.nudges <- n:
		return
	default:
	}
	select {
	case <-d.nudges:
	default:
	}
	select {
	case d.nudges <- n:
	default:
	}
}

// Run 启动即对账一次，之后消费事件与周期对账，直到 ctx 取消。
func (d *Dispatcher) Run(ctx context.Context) {
	if d.cfg.Events != nil {
		go d.drain(ctx)
	}
	d.reconcile(ctx)
	ticker := time.NewTicker(d.cfg.Tick)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			d.reconcile(ctx)
		case n := <-d.nudges:
			d.handleNudge(ctx, n)
		}
	}
}

func (d *Dispatcher) handleNudge(ctx context.Context, n nudge) {
	switch n.kind {
	case nudgePause:
		d.pause(ctx, n.nodeID, n.sessionID, "previous turn did not succeed")
	case nudgeSucceeded:
		d.armAndDispatch(ctx, n.nodeID, n.sessionID)
	default:
		d.reconcileSession(ctx, n.nodeID, n.sessionID)
	}
}

// drain 订阅终止事件；Hub 淘汰慢订阅者会关闭通道，必须重订阅。
func (d *Dispatcher) drain(ctx context.Context) {
	for ctx.Err() == nil {
		events, cancel := d.cfg.Events.Subscribe(eventBuffer)
		d.consumeEvents(ctx, events)
		cancel()
	}
}

func (d *Dispatcher) consumeEvents(ctx context.Context, events <-chan event.Event) {
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-events:
			if !ok {
				return
			}
			if ev.NodeID == "" || ev.SessionID == "" {
				continue
			}
			switch ev.Type {
			case "session.execution.succeeded":
				d.push(nudge{nodeID: ev.NodeID, sessionID: ev.SessionID, kind: nudgeSucceeded})
			case "session.execution.failed", "session.execution.interrupted":
				d.push(nudge{nodeID: ev.NodeID, sessionID: ev.SessionID, kind: nudgePause})
			}
		}
	}
}

func (d *Dispatcher) reconcile(ctx context.Context) {
	now := d.cfg.Now()
	stale, err := d.st.FailStaleSessionPrompts(ctx, now.Add(-d.cfg.StaleAfter), "dispatch interrupted")
	if err != nil {
		logs.Warnf("sessionqueue: recover stale prompts: %v", err)
	} else {
		seen := make(map[string]struct{})
		for _, item := range stale {
			key := item.NodeID + "/" + item.SessionID
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			_, _ = d.st.PauseSessionPrompts(ctx, item.NodeID, item.SessionID, "previous dispatch interrupted")
			d.notify(ctx, item.NodeID, item.SessionID)
		}
	}
	keys, err := d.st.ListPendingSessionKeys(ctx)
	if err != nil {
		logs.Warnf("sessionqueue: list pending keys: %v", err)
		return
	}
	for _, key := range keys {
		if ctx.Err() != nil {
			return
		}
		d.reconcileSession(ctx, key.NodeID, key.SessionID)
	}
}

func (d *Dispatcher) pause(ctx context.Context, nodeID, sessionID, message string) {
	affected, err := d.st.PauseSessionPrompts(ctx, nodeID, sessionID, message)
	if err != nil {
		logs.Warnf("sessionqueue: pause %s/%s: %v", nodeID, sessionID, err)
		return
	}
	if affected > 0 {
		d.notify(ctx, nodeID, sessionID)
	}
}

// armAndDispatch 在收到成功事件时只武装队首；后续项必须等下一轮成功。
func (d *Dispatcher) armAndDispatch(ctx context.Context, nodeID, sessionID string) {
	head, ok, err := d.st.HeadSessionPrompt(ctx, nodeID, sessionID)
	if err != nil {
		logs.Warnf("sessionqueue: head %s/%s: %v", nodeID, sessionID, err)
		return
	}
	if !ok || head.Status != store.QueuedPromptPending {
		return
	}
	if !head.Armed {
		if _, err := d.st.ArmSessionPrompt(ctx, head.ID); err != nil {
			logs.Warnf("sessionqueue: arm prompt %s: %v", head.ID, err)
			return
		}
		head.Armed = true
	}
	d.dispatchArmed(ctx, head)
}

// reconcileSession 用可信会话状态补偿丢失事件：成功才武装，失败/未知保守暂停。
func (d *Dispatcher) reconcileSession(ctx context.Context, nodeID, sessionID string) {
	head, ok, err := d.st.HeadSessionPrompt(ctx, nodeID, sessionID)
	if err != nil {
		logs.Warnf("sessionqueue: head %s/%s: %v", nodeID, sessionID, err)
		return
	}
	if !ok || head.Status != store.QueuedPromptPending {
		return
	}
	if head.Armed {
		d.dispatchArmed(ctx, head)
		return
	}
	state, found, err := d.sessionState(ctx, nodeID, sessionID, head.Directory)
	if err != nil {
		logs.Warnf("sessionqueue: check session %s/%s: %v", nodeID, sessionID, err)
		return
	}
	if !found {
		d.failHead(ctx, head, "session not found")
		return
	}
	if state.Running {
		return
	}
	if !state.StateKnown {
		// 引擎未上报执行态（DSH），无法区分运行与空闲，留给实时事件。
		return
	}
	switch state.Outcome {
	case "succeeded":
		if _, err := d.st.ArmSessionPrompt(ctx, head.ID); err != nil {
			logs.Warnf("sessionqueue: arm prompt %s: %v", head.ID, err)
			return
		}
		head.Armed = true
		d.dispatchArmed(ctx, head)
	case "failed", "interrupted":
		d.pause(ctx, nodeID, sessionID, "previous turn "+state.Outcome)
	default:
		d.pause(ctx, nodeID, sessionID, "previous turn outcome unknown")
	}
}

// dispatchArmed 只在队首已武装且会话空闲时派发一条；成功后不继续，
// 下一条必须等新的一轮 session.execution.succeeded。
func (d *Dispatcher) dispatchArmed(ctx context.Context, head store.SessionQueuedPrompt) {
	if head.Status != store.QueuedPromptPending || !head.Armed {
		return
	}
	state, found, err := d.sessionState(ctx, head.NodeID, head.SessionID, head.Directory)
	if err != nil {
		logs.Warnf("sessionqueue: check session %s/%s: %v", head.NodeID, head.SessionID, err)
		return
	}
	if !found {
		d.failHead(ctx, head, "session not found")
		return
	}
	if state.Running {
		return
	}
	if _, err := d.sendClaimed(ctx, head, store.QueuedPromptPending); err != nil && !errors.Is(err, ErrConflict) {
		logs.Warnf("sessionqueue: dispatch %s/%s: %v", head.NodeID, head.SessionID, err)
	}
}

// SendNow 手动发送队首的暂停或失败消息；会话仍在执行时拒绝，保持串行语义。
func (d *Dispatcher) SendNow(ctx context.Context, nodeID, sessionID, id string) (store.SessionQueuedPrompt, error) {
	if d == nil {
		return store.SessionQueuedPrompt{}, errors.New("sessionqueue: dispatcher is unavailable")
	}
	head, ok, err := d.st.HeadSessionPrompt(ctx, nodeID, sessionID)
	if err != nil {
		return store.SessionQueuedPrompt{}, err
	}
	if !ok {
		return store.SessionQueuedPrompt{}, ErrNotFound
	}
	if head.ID != id {
		if _, exists, err := d.st.GetSessionPrompt(ctx, nodeID, sessionID, id); err != nil {
			return store.SessionQueuedPrompt{}, err
		} else if !exists {
			return store.SessionQueuedPrompt{}, ErrNotFound
		}
		return store.SessionQueuedPrompt{}, ErrNotHead
	}
	switch head.Status {
	case store.QueuedPromptPending, store.QueuedPromptPaused, store.QueuedPromptFailed:
	default:
		return store.SessionQueuedPrompt{}, ErrConflict
	}
	state, found, err := d.sessionState(ctx, nodeID, sessionID, head.Directory)
	if err != nil {
		return store.SessionQueuedPrompt{}, err
	}
	if !found {
		d.failHead(ctx, head, "session not found")
		return store.SessionQueuedPrompt{}, ErrNotFound
	}
	if state.Running {
		return store.SessionQueuedPrompt{}, ErrBusy
	}
	return d.sendClaimed(ctx, head, head.Status)
}

func (d *Dispatcher) failHead(ctx context.Context, head store.SessionQueuedPrompt, message string) {
	if _, err := d.st.MarkSessionPromptFailed(ctx, head.ID, store.QueuedPromptPending, message); err != nil {
		logs.Warnf("sessionqueue: mark prompt failed: %v", err)
	}
	_, _ = d.st.PauseSessionPrompts(ctx, head.NodeID, head.SessionID, message)
	d.notify(ctx, head.NodeID, head.SessionID)
}

func (d *Dispatcher) sendClaimed(ctx context.Context, item store.SessionQueuedPrompt, fromStatus string) (store.SessionQueuedPrompt, error) {
	now := d.cfg.Now()
	claimed, err := d.st.MarkSessionPromptSending(ctx, item.ID, fromStatus, now)
	if err != nil {
		return store.SessionQueuedPrompt{}, err
	}
	if !claimed {
		return store.SessionQueuedPrompt{}, ErrConflict
	}
	item.Status = store.QueuedPromptSending
	item.Armed = false
	if err := d.send(ctx, item); err != nil {
		message := err.Error()
		if _, markErr := d.st.MarkSessionPromptFailed(ctx, item.ID, store.QueuedPromptSending, message); markErr != nil {
			logs.Warnf("sessionqueue: mark prompt failed: %v", markErr)
		}
		_, _ = d.st.PauseSessionPrompts(ctx, item.NodeID, item.SessionID, message)
		item.Status = store.QueuedPromptFailed
		item.Error = message
		d.notify(ctx, item.NodeID, item.SessionID)
		return item, err
	}
	sentAt := d.cfg.Now()
	if _, err := d.st.MarkSessionPromptSent(ctx, item.ID, sentAt); err != nil {
		logs.Warnf("sessionqueue: mark prompt sent: %v", err)
		return item, err
	}
	item.Status = store.QueuedPromptSent
	item.Error = ""
	item.SentAt = &sentAt
	_, _ = d.st.ResumePausedSessionPrompts(ctx, item.NodeID, item.SessionID)
	d.notify(ctx, item.NodeID, item.SessionID)
	return item, nil
}

func (d *Dispatcher) send(ctx context.Context, item store.SessionQueuedPrompt) error {
	if item.CommandName != "" {
		// shortcut: 命令接口没有幂等键，响应丢失后手动重发可能重复执行一次，等 agent 支持 idempotency_key 再补齐。
		_, err := d.call(ctx, item.NodeID, "session.command", struct {
			SessionID string `json:"session_id"`
			Name      string `json:"name"`
			Text      string `json:"text"`
		}{
			SessionID: item.SessionID,
			Name:      item.CommandName,
			Text:      item.Text,
		})
		return err
	}
	_, err := d.call(ctx, item.NodeID, "session.prompt", struct {
		SessionID      string                    `json:"session_id"`
		Text           string                    `json:"text"`
		IdempotencyKey string                    `json:"idempotency_key"`
		Skills         []store.QueuedPromptSkill `json:"skills,omitempty"`
	}{
		SessionID:      item.SessionID,
		Text:           item.Text,
		IdempotencyKey: item.IdempotencyKey,
		Skills:         item.Skills,
	})
	return err
}

type sessionState struct {
	Running    bool
	StateKnown bool
	Outcome    string
}

func (d *Dispatcher) sessionState(ctx context.Context, nodeID, sessionID, directory string) (sessionState, bool, error) {
	raw, err := d.call(ctx, nodeID, "session.list", struct {
		Directory string `json:"directory"`
	}{Directory: directory})
	if err != nil {
		return sessionState{}, false, err
	}
	var rows []struct {
		ID         string `json:"id"`
		Running    bool   `json:"running"`
		StateKnown bool   `json:"stateKnown"`
		Outcome    string `json:"outcome"`
	}
	if err := json.Unmarshal(raw, &rows); err != nil {
		return sessionState{}, false, fmt.Errorf("decode session.list on node %q: %w", nodeID, err)
	}
	for _, row := range rows {
		if row.ID == sessionID {
			return sessionState{Running: row.Running, StateKnown: row.StateKnown, Outcome: row.Outcome}, true, nil
		}
	}
	return sessionState{}, false, nil
}

func (d *Dispatcher) call(ctx context.Context, nodeID, method string, params any) (json.RawMessage, error) {
	encoded, err := json.Marshal(params)
	if err != nil {
		return nil, fmt.Errorf("encode %s params: %w", method, err)
	}
	reqCtx, cancel := context.WithTimeout(ctx, d.cfg.RequestTimeout)
	defer cancel()
	out, err := d.router.Request(reqCtx, nodeID, method, encoded)
	if err != nil {
		return nil, fmt.Errorf("%s on node %q: %w", method, nodeID, err)
	}
	return out, nil
}

func (d *Dispatcher) notify(ctx context.Context, nodeID, sessionID string) {
	if d.onChange != nil {
		d.onChange(ctx, nodeID, sessionID)
	}
}
