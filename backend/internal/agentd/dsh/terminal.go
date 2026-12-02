package dsh

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"sync"

	"github.com/insmtx/lework/backend/internal/agentd/opencode"
)

// defaultTerminalCols/defaultTerminalRows 是缺省视口，与 OpenCode 侧一致。
const (
	defaultTerminalCols = 80
	defaultTerminalRows = 24
)

// terminalState 是本地保存的附件身份；0.2.x 的 terminal/create 不返回
// controllerId，所以附件 id 由 Backend 生成并在 attach/follow 间复用。
type terminalState struct {
	SessionID    string
	AttachmentID string
}

// dshTerminalAttachment 把 terminal/follow 的流包装成 TerminalAttachment。
type dshTerminalAttachment struct {
	client       rpcClient
	stream       EventStream
	sessionID    string
	terminalID   string
	attachmentID string

	closeOnce sync.Once
	closeErr  error
}

// CreateTerminal 建终端并登记附件；终端没拿到 id 时 client 已经报错。
func (b *Backend) CreateTerminal(ctx context.Context, sessionID string, req opencode.CreateTerminalRequest) (opencode.PersistentTerminal, error) {
	size := req.Size
	if size.Cols <= 0 || size.Rows <= 0 {
		size = opencode.TerminalSize{Cols: defaultTerminalCols, Rows: defaultTerminalRows}
	}

	info, err := b.client.CreateTerminal(ctx, sessionID, size.Cols, size.Rows)
	if err != nil {
		return opencode.PersistentTerminal{}, err
	}
	attachmentID, err := newUUID()
	if err != nil {
		return opencode.PersistentTerminal{}, fmt.Errorf("dsh: generate terminal attachment id: %w", err)
	}

	b.mu.Lock()
	b.terminals[info.ID] = terminalState{SessionID: sessionID, AttachmentID: attachmentID}
	b.mu.Unlock()

	return opencode.PersistentTerminal{
		ID:     info.ID,
		Title:  "Lework Terminal",
		Status: "running",
		Size:   size,
	}, nil
}

// AttachTerminal 用保存的附件 id 打开 follow 流；同一终端重复 attach 会各自
// 拿到一条流，由调用方负责关闭。
func (b *Backend) AttachTerminal(ctx context.Context, sessionID, terminalID string) (opencode.TerminalAttachment, error) {
	b.mu.Lock()
	state, ok := b.terminals[terminalID]
	b.mu.Unlock()
	if !ok {
		return nil, fmt.Errorf("dsh: unknown terminal %q", terminalID)
	}

	stream, err := b.client.FollowTerminal(ctx, sessionID, terminalID, state.AttachmentID)
	if err != nil {
		return nil, err
	}
	if stream == nil {
		return nil, fmt.Errorf("dsh: terminal/follow returned nil stream")
	}
	return &dshTerminalAttachment{
		client:       b.client,
		stream:       stream,
		sessionID:    sessionID,
		terminalID:   terminalID,
		attachmentID: state.AttachmentID,
	}, nil
}

// CloseTerminal 关闭远端终端并清掉本地状态；未知终端不是幂等成功。
func (b *Backend) CloseTerminal(ctx context.Context, sessionID, terminalID string) error {
	b.mu.Lock()
	_, ok := b.terminals[terminalID]
	b.mu.Unlock()
	if !ok {
		return fmt.Errorf("dsh: unknown terminal %q", terminalID)
	}

	if err := b.client.CloseTerminal(ctx, sessionID, terminalID); err != nil {
		return err
	}
	b.mu.Lock()
	delete(b.terminals, terminalID)
	b.mu.Unlock()
	return nil
}

// terminalFrame 是 terminal/follow 三种帧的并集。
type terminalFrame struct {
	Type   string `json:"type"`
	Screen string `json:"screen"`
	Data   string `json:"data"`
	Info   struct {
		State string `json:"state"`
	} `json:"info"`
}

// Read 把 follow 帧翻译成输出字节：snapshot 返回整屏，output 返回增量，
// exited/failed 转成 io.EOF；空屏与空输出也返回，pump 会继续读下一帧。
func (a *dshTerminalAttachment) Read(ctx context.Context) (int, []byte, error) {
	for {
		raw, err := a.stream.Next(ctx)
		if err != nil {
			return 0, nil, err
		}
		var frame terminalFrame
		if err := json.Unmarshal(raw, &frame); err != nil {
			return 0, nil, fmt.Errorf("decode dsh terminal frame: %w", err)
		}
		switch frame.Type {
		case "snapshot":
			data := []byte(frame.Screen)
			return len(data), data, nil
		case "output":
			data := []byte(frame.Data)
			return len(data), data, nil
		case "state":
			if frame.Info.State == "exited" || frame.Info.State == "failed" {
				return 0, nil, io.EOF
			}
		}
	}
}

// WriteInput 把键盘字节原样转发；DSH 只接受 UTF-8 字符串。
func (a *dshTerminalAttachment) WriteInput(ctx context.Context, data []byte) error {
	return a.client.WriteTerminal(ctx, a.sessionID, a.terminalID, a.attachmentID, data)
}

// Resize 转发视口变化。
func (a *dshTerminalAttachment) Resize(ctx context.Context, size opencode.TerminalSize) error {
	return a.client.ResizeTerminal(ctx, a.sessionID, a.terminalID, a.attachmentID, size.Cols, size.Rows)
}

// Close 关流且幂等；后续调用返回第一次的关闭结果。
func (a *dshTerminalAttachment) Close() error {
	a.closeOnce.Do(func() {
		a.closeErr = a.stream.Close()
	})
	return a.closeErr
}

var _ opencode.TerminalAttachment = (*dshTerminalAttachment)(nil)
var _ opencode.TerminalBackend = (*Backend)(nil)
