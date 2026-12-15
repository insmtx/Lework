// Package engine 定义节点 agent 可替换的执行引擎（OpenCode、DSH、PI、Codex）共享的
// 会话后端与事件源契约，让上层不必关心具体引擎。
package engine

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/insmtx/lework/backend/internal/agentd/opencode"
)

// 支持的引擎名称；Session.Engine 使用这些值。
const (
	OpenCode = "opencode"
	DSH      = "dsh"
	PI       = "pi"
	Codex    = "codex"
)

// SessionBackend 是各引擎必须实现的会话操作集合，签名与 opencode.Client 对齐。
type SessionBackend interface {
	ListSessions(ctx context.Context, directory string) ([]opencode.Session, error)
	CreateSession(ctx context.Context, directory string) (opencode.Session, error)
	RenameSession(ctx context.Context, sessionID, title string) error
	DeleteSession(ctx context.Context, sessionID string) error
	Prompt(ctx context.Context, sessionID, text string, skills []opencode.SkillRef) (string, error)
	Messages(ctx context.Context, sessionID string, limit int, cursor string) (opencode.MessagePage, error)
	SessionDiff(ctx context.Context, sessionID, from, to string, contextLines int) ([]opencode.FileDiff, error)
	Interrupt(ctx context.Context, sessionID string, resume bool) (opencode.InterruptResult, error)
	ReplyPermission(ctx context.Context, sessionID, permissionID, decision, message string) error
	ListPermissions(ctx context.Context) ([]opencode.PermissionRequest, error)
	// 模型选择是跨引擎必选能力：目录实时读引擎配置，切换只影响后续回合。
	ListSessionModels(ctx context.Context, directory string) (opencode.ModelCatalog, error)
	SelectSessionModel(ctx context.Context, sessionID, providerID, modelID string) error
}

// EventSource 暴露单个引擎的事件流。
type EventSource interface {
	SubscribeEvents(ctx context.Context) (<-chan opencode.Event, error)
}

// Merger 把多个引擎的事件流合并成一条，供 runner 统一消费。
type Merger struct {
	sources []EventSource
}

// NewMerger 构造一个按固定顺序订阅的事件合并器。
func NewMerger(sources ...EventSource) *Merger {
	return &Merger{sources: sources}
}

// SubscribeEvents 同步订阅所有源，合并成功订阅的事件流。
//
// 第 0 个是主事件源（OpenCode），必须订阅成功：它失败时返回错误，让 runner
// 重连并重试。忽略主源会让合并器退化成只有次要引擎，而次要引擎的流不会关闭，
// OpenCode 重启后就再也没人重新订阅它，控制面从此收不到会话状态。
//
// 其余源失败时忽略（引擎可能未启动）。只有主事件源关闭时才关闭合并通道；
// 其他源关闭只结束它自己的转发 goroutine，因为单个引擎的故障不应触发整节点
// resync 并清空控制面状态。ctx 取消时所有 goroutine 退出并关闭合并通道。
func (m *Merger) SubscribeEvents(ctx context.Context) (<-chan opencode.Event, error) {
	var chans []<-chan opencode.Event
	for i, src := range m.sources {
		ch, err := src.SubscribeEvents(ctx)
		if err == nil && ch == nil {
			err = errors.New("nil event channel")
		}
		if err != nil {
			if i == 0 {
				return nil, fmt.Errorf("engine: primary event source unavailable: %w", err)
			}
			continue
		}
		chans = append(chans, ch)
	}
	if len(chans) == 0 {
		return nil, errors.New("engine: no event source available")
	}

	done := make(chan struct{})
	var once sync.Once
	stop := func() { once.Do(func() { close(done) }) }

	out := make(chan opencode.Event)
	var wg sync.WaitGroup
	for i, ch := range chans {
		primary := i == 0
		wg.Add(1)
		go func(ch <-chan opencode.Event, primary bool) {
			defer wg.Done()
			for {
				select {
				case <-ctx.Done():
					return
				case <-done:
					return
				case ev, ok := <-ch:
					if !ok {
						// A non-primary outage ends only this forwarder; the
						// merged stream stays open for the other engines.
						if primary {
							stop()
						}
						return
					}
					select {
					case out <- ev:
					case <-ctx.Done():
						return
					case <-done:
						return
					}
				}
			}
		}(ch, primary)
	}
	go func() {
		wg.Wait()
		stop()
		close(out)
	}()
	return out, nil
}
