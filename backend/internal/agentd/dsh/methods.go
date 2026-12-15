package dsh

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/insmtx/lework/backend/internal/agentd/opencode"
)

// ErrNoChanges 表示会话在该轮没有改动；DSH 用 404 表达这一状态。
var ErrNoChanges = errors.New("dsh: no changes")

// SessionListItem 是 session/list 与 session/create 归一化后的会话条目。
type SessionListItem struct {
	ID        string
	Cwd       string
	Title     string
	ParentID  string
	UpdatedAt time.Time
	// Running 来自 DSH session/list 的实时执行状态；冷会话固定为 false。
	Running bool
	// Model 是会话下一次生成使用的模型；DSH 未上报时为 nil。
	Model *opencode.ModelRef
}

// modelSelectionRef 是 DSH 会话投影里的模型引用。
type modelSelectionRef struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
}

// modelSelection 是会话投影 values.modelSelection；next 生效前回退 lastUsed。
type modelSelection struct {
	LastUsed *modelSelectionRef `json:"lastUsed"`
	Next     *modelSelectionRef `json:"next"`
}

// ModelSelection 是模型目录的默认选择。
type ModelSelection struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
}

// ModelEntry 是某 provider 下的一个可选模型。
type ModelEntry struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// ModelGroup 是一个 provider 及其模型。
type ModelGroup struct {
	ID     string       `json:"id"`
	Name   string       `json:"name"`
	Models []ModelEntry `json:"models"`
}

// ModelFailure 表示某个 provider 的模型列表读取失败。
type ModelFailure struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Message string `json:"message"`
}

// ModelCatalog 是 DSH 的模型目录；部分 provider 失败时仍返回其余分组。
type ModelCatalog struct {
	Default  ModelSelection `json:"default"`
	Groups   []ModelGroup   `json:"groups"`
	Failures []ModelFailure `json:"failures"`
}

// sessionListResponse 对应 session/list 的 result.value；列表键是 items 而非 sessions。
type sessionListResponse struct {
	Items []sessionItemWire `json:"items"`
}

type sessionItemWire struct {
	SessionID       string `json:"sessionId"`
	Cwd             string `json:"cwd"`
	ParentSessionID string `json:"parentSessionId"`
	UpdatedAt       int64  `json:"updatedAt"`
	Running         bool   `json:"running"`
	Projections     struct {
		Values struct {
			Title          string          `json:"title"`
			ModelSelection *modelSelection `json:"modelSelection"`
		} `json:"values"`
	} `json:"projections"`
}

// item 摊平一层 projections，调用方不关心 DSH 的内部投影结构。
func (w sessionItemWire) item() SessionListItem {
	item := SessionListItem{
		ID:       w.SessionID,
		Cwd:      w.Cwd,
		Title:    w.Projections.Values.Title,
		ParentID: w.ParentSessionID,
		Running:  w.Running,
	}
	if w.UpdatedAt > 0 {
		item.UpdatedAt = time.UnixMilli(w.UpdatedAt)
	}
	if selection := w.Projections.Values.ModelSelection; selection != nil {
		chosen := selection.Next
		if chosen == nil {
			chosen = selection.LastUsed
		}
		if chosen != nil && chosen.Model != "" {
			item.Model = &opencode.ModelRef{ProviderID: chosen.Provider, ID: chosen.Model}
		}
	}
	return item
}

// ListSessionItems 返回全部会话；DSH 的列表接口没有分页。
func (c *Client) ListSessionItems(ctx context.Context) ([]SessionListItem, error) {
	raw, err := c.CallKey(ctx, "session/list", "_request", struct{}{})
	if err != nil {
		return nil, err
	}
	var out sessionListResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("decode dsh session/list result: %w", err)
	}
	items := make([]SessionListItem, 0, len(out.Items))
	for _, w := range out.Items {
		items = append(items, w.item())
	}
	return items, nil
}

// CreateWorkspace 注册工作区；路径已存在时 created 为 false。
func (c *Client) CreateWorkspace(ctx context.Context, path string) (bool, error) {
	raw, err := c.Call(ctx, "workspace/create", struct {
		Path string `json:"path"`
	}{Path: path})
	if err != nil {
		return false, err
	}
	var out struct {
		Created bool `json:"created"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return false, fmt.Errorf("decode dsh workspace/create result: %w", err)
	}
	return out.Created, nil
}

// CreateSession 先补工作区再建会话；create 只回 sessionId，标题与时间留给列表补齐。
func (c *Client) CreateSession(ctx context.Context, cwd string) (SessionListItem, error) {
	if _, err := c.CreateWorkspace(ctx, cwd); err != nil {
		return SessionListItem{}, err
	}
	raw, err := c.Call(ctx, "session/create", struct {
		Cwd string `json:"cwd"`
	}{Cwd: cwd})
	if err != nil {
		return SessionListItem{}, err
	}
	var out struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return SessionListItem{}, fmt.Errorf("decode dsh session/create result: %w", err)
	}
	// 空 id 会让后续所有调用带上空 sessionId，宁可在这里失败。
	if out.SessionID == "" {
		return SessionListItem{}, fmt.Errorf("dsh session/create returned empty sessionId")
	}
	return SessionListItem{ID: out.SessionID, Cwd: cwd}, nil
}

// ModelCatalog 返回全部 provider 与可选模型；无参数方法发空对象 args。
func (c *Client) ModelCatalog(ctx context.Context) (ModelCatalog, error) {
	raw, err := c.CallArgs(ctx, "session/modelCatalog", struct{}{})
	if err != nil {
		return ModelCatalog{}, err
	}
	var out ModelCatalog
	if err := json.Unmarshal(raw, &out); err != nil {
		return ModelCatalog{}, fmt.Errorf("decode dsh session/modelCatalog result: %w", err)
	}
	// 全部 provider 都失败时没有可选项，返回错误让上层显示原因。
	if len(out.Groups) == 0 && len(out.Failures) > 0 {
		return ModelCatalog{}, fmt.Errorf("dsh session/modelCatalog: %s", modelFailureText(out.Failures))
	}
	return out, nil
}

// modelFailureText 拼接失败 provider 的展示信息。
func modelFailureText(failures []ModelFailure) string {
	parts := make([]string, 0, len(failures))
	for _, failure := range failures {
		name := failure.Name
		if name == "" {
			name = failure.ID
		}
		parts = append(parts, fmt.Sprintf("%s: %s", name, failure.Message))
	}
	return strings.Join(parts, "; ")
}

// SelectModel 切换会话下一轮使用的模型。
func (c *Client) SelectModel(ctx context.Context, sessionID, provider, model string) error {
	_, err := c.Call(ctx, "session/selectModel", struct {
		SessionID string `json:"sessionId"`
		Provider  string `json:"provider"`
		Model     string `json:"model"`
	}{SessionID: sessionID, Provider: provider, Model: model})
	return err
}

// RenameSession 修改会话标题。
func (c *Client) RenameSession(ctx context.Context, sessionID, title string) error {
	_, err := c.Call(ctx, "session/rename", struct {
		SessionID string `json:"sessionId"`
		Title     string `json:"title"`
	}{SessionID: sessionID, Title: title})
	return err
}

// CancelSession 取消会话当前正在执行的一轮。
func (c *Client) CancelSession(ctx context.Context, sessionID string) error {
	_, err := c.Call(ctx, "session/cancel", struct {
		SessionID string `json:"sessionId"`
	}{SessionID: sessionID})
	return err
}

// Prompt 以 queue 模式把一条文本消息排入会话。
func (c *Client) Prompt(ctx context.Context, sessionID, text string) error {
	requestID, err := newUUID()
	if err != nil {
		return err
	}
	_, err = c.Call(ctx, "session/prompt", struct {
		RequestID string          `json:"requestId"`
		SessionID string          `json:"sessionId"`
		Mode      string          `json:"mode"`
		Content   []promptContent `json:"content"`
	}{
		RequestID: requestID,
		SessionID: sessionID,
		Mode:      "queue",
		Content:   []promptContent{{Type: "text", Text: text}},
	})
	return err
}

type promptContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// ArchiveSession 归档会话并停止其活动；DSH 把归档挂在 workspace 方法下。
func (c *Client) ArchiveSession(ctx context.Context, sessionID string) error {
	_, err := c.Call(ctx, "workspace/archiveSession", struct {
		SessionID    string `json:"sessionId"`
		StopActivity bool   `json:"stopActivity"`
	}{SessionID: sessionID, StopActivity: true})
	return err
}

// ChangesSummary 汇总某轮会话改动；404 表示该轮没有改动。
type ChangesSummary struct {
	Turn    int           `json:"turn"`
	Cwd     string        `json:"cwd"`
	Files   []ChangesFile `json:"files"`
	Total   int           `json:"total"`
	Added   int           `json:"added"`
	Deleted int           `json:"deleted"`
}

// ChangesFile 是 summary 里的单个文件改动。
type ChangesFile struct {
	Path      string `json:"path"`
	Display   string `json:"display"`
	Added     int    `json:"added"`
	Deleted   int    `json:"deleted"`
	Binary    bool   `json:"binary"`
	Oversized bool   `json:"oversized"`
}

// ChangesDiff 是单个文件的 diff。
type ChangesDiff struct {
	Kind  string     `json:"kind"`
	Hunks []DiffHunk `json:"hunks"`
}

// DiffHunk 是一段连续改动，Lines 已带 +/- 前缀。
type DiffHunk struct {
	OldStart int      `json:"oldStart"`
	OldLines int      `json:"oldLines"`
	NewStart int      `json:"newStart"`
	NewLines int      `json:"newLines"`
	Lines    []string `json:"lines"`
}

// ChangesSummary 取会话某轮的改动汇总。
func (c *Client) ChangesSummary(ctx context.Context, sessionID string, seq int) (ChangesSummary, error) {
	var out ChangesSummary
	query := url.Values{"sessionId": {sessionID}, "seq": {strconv.Itoa(seq)}}
	if err := c.getChanges(ctx, "/api/changes.summary", query, &out); err != nil {
		return ChangesSummary{}, err
	}
	return out, nil
}

// ChangesDiff 取会话某轮第 index 个文件的 diff。
func (c *Client) ChangesDiff(ctx context.Context, sessionID string, seq, index int) (ChangesDiff, error) {
	var out ChangesDiff
	query := url.Values{
		"sessionId": {sessionID},
		"seq":       {strconv.Itoa(seq)},
		"index":     {strconv.Itoa(index)},
	}
	if err := c.getChanges(ctx, "/api/changes.diff", query, &out); err != nil {
		return ChangesDiff{}, err
	}
	return out, nil
}

// getChanges 把 404 统一映射成 ErrNoChanges，其余错误原样返回。
func (c *Client) getChanges(ctx context.Context, path string, query url.Values, out any) error {
	err := c.GetJSON(ctx, path, query, out)
	if err == nil {
		return nil
	}
	var status *statusError
	if errors.As(err, &status) && status.status == http.StatusNotFound {
		return ErrNoChanges
	}
	return err
}

// TerminalInfo 是 terminal/create 的返回，controllerId 即后续 write/follow 的 attachmentId。
type TerminalInfo struct {
	ID           string `json:"id"`
	ControllerID string `json:"controllerId"`
}

// terminalCreateArgs 顶层混排 agentId 与 request，不能走 Call 的单参数包装。
type terminalCreateArgs struct {
	AgentID string                `json:"agentId"`
	Request terminalCreateRequest `json:"request"`
}

type terminalCreateRequest struct {
	ID   string `json:"id"`
	Cols int    `json:"cols"`
	Rows int    `json:"rows"`
}

// CreateTerminal 打开一个终端；id 由我们生成，便于在同一会话内复用它做 attach。
func (c *Client) CreateTerminal(ctx context.Context, sessionID string, cols, rows int) (TerminalInfo, error) {
	id, err := newUUID()
	if err != nil {
		return TerminalInfo{}, err
	}
	raw, err := c.CallArgs(ctx, "terminal/create", terminalCreateArgs{
		AgentID: sessionID,
		Request: terminalCreateRequest{ID: id, Cols: cols, Rows: rows},
	})
	if err != nil {
		return TerminalInfo{}, err
	}
	var info TerminalInfo
	if err := json.Unmarshal(raw, &info); err != nil {
		return TerminalInfo{}, fmt.Errorf("decode dsh terminal/create result: %w", err)
	}
	// 空 id 会让后续 write/close/follow 定位不到终端。
	if info.ID == "" {
		return TerminalInfo{}, fmt.Errorf("dsh terminal/create returned empty terminal id")
	}
	return info, nil
}

// WriteTerminal 把键盘输入原样写成 UTF-8 字符串，DSH 不接受 base64。
func (c *Client) WriteTerminal(ctx context.Context, sessionID, terminalID, attachmentID string, data []byte) error {
	_, err := c.CallArgs(ctx, "terminal/write", struct {
		AgentID      string `json:"agentId"`
		ID           string `json:"id"`
		AttachmentID string `json:"attachmentId"`
		Data         string `json:"data"`
	}{
		AgentID:      sessionID,
		ID:           terminalID,
		AttachmentID: attachmentID,
		Data:         string(data),
	})
	return err
}

// ResizeTerminal 更新终端尺寸。
func (c *Client) ResizeTerminal(ctx context.Context, sessionID, terminalID, attachmentID string, cols, rows int) error {
	_, err := c.CallArgs(ctx, "terminal/resize", struct {
		AgentID      string `json:"agentId"`
		ID           string `json:"id"`
		AttachmentID string `json:"attachmentId"`
		Cols         int    `json:"cols"`
		Rows         int    `json:"rows"`
	}{
		AgentID:      sessionID,
		ID:           terminalID,
		AttachmentID: attachmentID,
		Cols:         cols,
		Rows:         rows,
	})
	return err
}

// CloseTerminal 关闭终端。
func (c *Client) CloseTerminal(ctx context.Context, sessionID, terminalID string) error {
	_, err := c.CallArgs(ctx, "terminal/close", struct {
		AgentID string `json:"agentId"`
		ID      string `json:"id"`
	}{AgentID: sessionID, ID: terminalID})
	return err
}

// FollowTerminal 打开终端输出流；调用方负责 Close。
func (c *Client) FollowTerminal(ctx context.Context, sessionID, terminalID, attachmentID string) (EventStream, error) {
	return c.OpenStream(ctx, "terminal/follow", struct {
		AgentID      string `json:"agentId"`
		ID           string `json:"id"`
		AttachmentID string `json:"attachmentId"`
	}{
		AgentID:      sessionID,
		ID:           terminalID,
		AttachmentID: attachmentID,
	})
}

// newUUID 生成 RFC 4122 v4 形式的 id；终端 id 与 prompt requestId 共用。
func newUUID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("generate dsh uuid: %w", err)
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}
