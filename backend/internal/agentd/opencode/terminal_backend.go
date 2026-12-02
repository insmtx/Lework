package opencode

import "context"

// TerminalAttachment is one live attachment to a persistent terminal. It is
// the engine-facing view of *TerminalConn, letting an alternate engine supply
// its own transport without importing the handler.
type TerminalAttachment interface {
	Read(context.Context) (int, []byte, error)
	WriteInput(context.Context, []byte) error
	Resize(context.Context, TerminalSize) error
	Close() error
}

// TerminalBackend creates, attaches and closes session-scoped terminals. The
// session id is carried for engines that scope terminals per session.
type TerminalBackend interface {
	CreateTerminal(ctx context.Context, sessionID string, req CreateTerminalRequest) (PersistentTerminal, error)
	AttachTerminal(ctx context.Context, sessionID, terminalID string) (TerminalAttachment, error)
	CloseTerminal(ctx context.Context, sessionID, terminalID string) error
}

// terminalAPI 是终端后端真正依赖的 OpenCode 方法；*Client 与 handler 的
// OpenCodeAPI 都满足这个窄接口。
type terminalAPI interface {
	CreatePersistentTerminal(ctx context.Context, sessionID string, req CreateTerminalRequest) (PersistentTerminal, error)
	ConnectPersistentTerminal(ctx context.Context, ptyID string) (*TerminalConn, error)
	ClosePersistentTerminal(ctx context.Context, ptyID string) error
}

// OpenCodeTerminalBackend 把 OpenCode 客户端适配成 TerminalBackend。
type OpenCodeTerminalBackend struct{ api terminalAPI }

// NewTerminalBackend 包装 api；连接生命周期仍由调用方负责。
func NewTerminalBackend(api terminalAPI) OpenCodeTerminalBackend {
	return OpenCodeTerminalBackend{api: api}
}

func (b OpenCodeTerminalBackend) CreateTerminal(ctx context.Context, sessionID string, req CreateTerminalRequest) (PersistentTerminal, error) {
	return b.api.CreatePersistentTerminal(ctx, sessionID, req)
}

// AttachTerminal 忽略 sessionID：OpenCode 的 pty id 已经全局唯一。
func (b OpenCodeTerminalBackend) AttachTerminal(ctx context.Context, _ string, terminalID string) (TerminalAttachment, error) {
	return b.api.ConnectPersistentTerminal(ctx, terminalID)
}

// CloseTerminal 忽略 sessionID；删除 pty 不需要会话上下文。
func (b OpenCodeTerminalBackend) CloseTerminal(ctx context.Context, _ string, terminalID string) error {
	return b.api.ClosePersistentTerminal(ctx, terminalID)
}

var _ TerminalAttachment = (*TerminalConn)(nil)
var _ TerminalBackend = OpenCodeTerminalBackend{}
