// Package opencode is a thin HTTP/SSE client for a locally running
// `opencode serve` process (OpenCode V2 API).
//
// The agent runs one opencode process per task and reaches it over loopback,
// so this package wraps only the endpoints the agent daemon needs. Endpoint
// paths and payload shapes were probed against opencode v2.0.32 and are
// recorded in docs/design/2026-11-01-i0-findings.md.
package opencode

import (
	"bytes"
	"encoding/json"
	"strings"
	"time"

	"github.com/insmtx/lework/backend/pkg/messaging"
)

// Session is a conversation bound to a working directory.
//
// The wire shape nests the directory under "location" and timestamps under
// "time" as Unix milliseconds, so UnmarshalJSON flattens both into the fields
// below. Only the fields the agent needs are projected.
type Session struct {
	ID string `json:"id"`
	// Directory is the absolute working directory the session was created in.
	Directory string `json:"directory,omitempty"`
	// ProjectID groups sessions that belong to the same repository or
	// directory. OpenCode hashes the git root commit for repositories and the
	// canonical path for plain directories, so the same repo cloned on two
	// machines reports one id; uncommitted repositories all report "global".
	ProjectID string `json:"projectID,omitempty"`
	// Subpath is the path of Directory relative to the project root. It is
	// empty when the session was created at the root itself.
	Subpath string `json:"subpath,omitempty"`
	// ParentID 非空表示这是子代理创建的会话：它属于父会话的内部执行，
	// 不是用户发起的会话，会话列表必须排除。
	ParentID  string    `json:"parentID,omitempty"`
	Title     string    `json:"title,omitempty"`
	UpdatedAt time.Time `json:"updatedAt,omitempty"`
	CreatedAt time.Time `json:"createdAt,omitempty"`
	Outcome   string    `json:"outcome,omitempty"`
	// StateKnown 表示引擎上报的 Running/Outcome 可信；未知引擎留空让
	// 控制面对账保守跳过，避免把运行中会话当成空闲。
	StateKnown bool `json:"stateKnown,omitempty"`
	// Running 表示会话当前有一次执行尚未结束。OpenCode 的 time.busy 是
	// 最近一次执行的开始时间，time.idle 是最近一次回到空闲的时间，因此
	// busy > idle 就是「在跑」。手机端子代理页用它区分正在执行的子会话，
	// 避免只靠标题猜归属。
	Running bool `json:"running,omitempty"`
	// Engine 标记会话由哪个执行引擎提供（engine.OpenCode / engine.Codex），
	// 由上层填充，OpenCode 响应里没有这个字段。
	Engine string `json:"engine,omitempty"`
	// Model 是会话当前使用的模型；引擎未上报时为空，前端显示「默认」。
	Model *ModelRef `json:"model,omitempty"`
	// Cost/Tokens are the engine's session-level totals, used to reconcile the
	// derived turn metrics. Nil means the engine does not report them.
	Cost   *Money      `json:"cost,omitempty"`
	Tokens *TokenUsage `json:"tokens,omitempty"`
	// Fork 非空表示这个会话是从另一个会话分叉出来的；来源标题由前端按
	// sessionID 在会话列表里解析。
	Fork *SessionFork `json:"fork,omitempty"`
}

// SessionFork 记录分叉来源与分叉点：原会话 ID，以及复制到的边界消息。
type SessionFork struct {
	SessionID string              `json:"sessionID"`
	Boundary  SessionForkBoundary `json:"boundary"`
}

// SessionForkBoundary 是分叉点。Type 为 "before" 时不含该消息，
// "through" 时包含该消息；messageID 指向边界消息。
type SessionForkBoundary struct {
	Type      string `json:"type"`
	MessageID string `json:"messageID,omitempty"`
}

// ModelRef 是会话实际使用的模型。ProviderID 表示模型来自哪个 provider，
// ID 是 provider 内的模型 id（不是 provider/model 复合串）。
type ModelRef struct {
	ProviderID string `json:"providerID,omitempty"`
	ID         string `json:"id"`
}

// ModelOption 是模型选择器里的一项，Name 供界面显示。
type ModelOption struct {
	ProviderID string `json:"providerID,omitempty"`
	ID         string `json:"id"`
	Name       string `json:"name"`
}

// ModelCatalog 是某目录下某引擎可选的模型列表；Default 为引擎默认模型，
// 引擎未上报时为空。
type ModelCatalog struct {
	Models  []ModelOption `json:"models"`
	Default *ModelRef     `json:"default,omitempty"`
}

// Project is one OpenCode project: a git repository root or a plain working
// directory. Callers treat ID as the grouping key, except for the "global"
// sentinel that OpenCode uses for repositories without commits.
type Project struct {
	ID        string      `json:"id"`
	Canonical string      `json:"canonical"`
	VCS       string      `json:"vcs,omitempty"`
	Time      ProjectTime `json:"time,omitempty"`
}

// Location is OpenCode's resolved view of a directory: the project it belongs
// to. A git worktree resolves to its main repository's canonical path, which is
// how the agent can authorize sessions created in a worktree.
type Location struct {
	Directory string          `json:"directory"`
	Project   LocationProject `json:"project"`
}

// LocationProject is the project an OpenCode location belongs to.
type LocationProject struct {
	ID        string `json:"id"`
	Directory string `json:"directory"`
	Canonical string `json:"canonical"`
}

// ProjectTime holds the millisecond timestamps OpenCode records per project.
type ProjectTime struct {
	Created int64 `json:"created,omitempty"`
	Updated int64 `json:"updated,omitempty"`
	Active  int64 `json:"active,omitempty"`
}

// Message is one turn in a session. Role is the wire "type" discriminator:
// "user", "assistant", "idle", or one of the metadata turn types. Text is the
// user prompt for user turns and the concatenated text parts for assistant
// turns, which is the authoritative reply text after a run.
type Message struct {
	ID      string        `json:"id"`
	Role    string        `json:"role"`
	Text    string        `json:"text,omitempty"`
	Parts   []ContentPart `json:"parts,omitempty"`
	Finish  string        `json:"finish,omitempty"`
	Outcome string        `json:"outcome,omitempty"`
	Error   *MessageError `json:"error,omitempty"`
	// Usage fields are projected only when the engine reports them; callers
	// treat nil as "unknown" rather than zero.
	Time   *MessageTime `json:"time,omitempty"`
	Cost   *Money       `json:"cost,omitempty"`
	Tokens *TokenUsage  `json:"tokens,omitempty"`
	Model  *ModelRef    `json:"model,omitempty"`
	// TurnID groups the item-level messages of one Codex turn; OpenCode leaves
	// it empty because one assistant message is already one turn.
	TurnID string `json:"turnID,omitempty"`
}

// MessageTime is the millisecond timeline of one assistant message. Completed
// is zero while a run is still streaming or after it was interrupted.
type MessageTime struct {
	Created   int64 `json:"created,omitempty"`
	Streamed  int64 `json:"streamed,omitempty"`
	Completed int64 `json:"completed,omitempty"`
}

// Money keeps OpenCode's {amount,currency} shape; the control plane converts
// it to integer micro-units before storing.
type Money struct {
	Amount   float64 `json:"amount"`
	Currency string  `json:"currency,omitempty"`
}

// UnmarshalJSON accepts both the documented object and the bare number that
// opencode v2.5.1 actually returns. A number carries no currency, so Currency
// stays empty and the usage report treats the amount as the engine's default.
func (m *Money) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) > 0 && trimmed[0] != '{' {
		var amount float64
		if err := json.Unmarshal(trimmed, &amount); err != nil {
			return err
		}
		m.Amount, m.Currency = amount, ""
		return nil
	}
	type plain Money
	var v plain
	if err := json.Unmarshal(trimmed, &v); err != nil {
		return err
	}
	*m = Money(v)
	return nil
}

// TokenUsage is the flattened token accounting of a message or session.
//
// UnmarshalJSON accepts both shapes: OpenCode's nested `cache{read,write}` and
// the flat `cacheRead/cacheWrite` this package itself marshals. The agent
// re-encodes messages before the control plane decodes them, so a decoder that
// only understood the nested shape would silently zero cache tokens.
type TokenUsage struct {
	Input      int64 `json:"input,omitempty"`
	Output     int64 `json:"output,omitempty"`
	Reasoning  int64 `json:"reasoning,omitempty"`
	CacheRead  int64 `json:"cacheRead,omitempty"`
	CacheWrite int64 `json:"cacheWrite,omitempty"`
}

// tokenUsageJSON is the union of the nested and flat wire shapes.
type tokenUsageJSON struct {
	Input      int64 `json:"input"`
	Output     int64 `json:"output"`
	Reasoning  int64 `json:"reasoning"`
	CacheRead  int64 `json:"cacheRead"`
	CacheWrite int64 `json:"cacheWrite"`
	Cache      *struct {
		Read  int64 `json:"read"`
		Write int64 `json:"write"`
	} `json:"cache"`
}

func (t *TokenUsage) UnmarshalJSON(data []byte) error {
	var wire tokenUsageJSON
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	t.Input = wire.Input
	t.Output = wire.Output
	t.Reasoning = wire.Reasoning
	t.CacheRead = wire.CacheRead
	t.CacheWrite = wire.CacheWrite
	if wire.Cache != nil {
		t.CacheRead = wire.Cache.Read
		t.CacheWrite = wire.Cache.Write
	}
	return nil
}

// PermissionRequest is a pending approval from OpenCode. It mirrors the
// permission.asked payload so the browser can rebuild a card from a snapshot
// after an event gap.
type PermissionRequest struct {
	ID        string   `json:"id"`
	SessionID string   `json:"sessionID"`
	Action    string   `json:"action"`
	Resources []string `json:"resources,omitempty"`
	Message   string   `json:"message,omitempty"`
}

// MessagePage is one page of session messages in chronological order. Next
// and Previous are opaque OpenCode cursors; Next points at an older page and
// is empty when the beginning of the session has been reached.
type MessagePage struct {
	Messages []Message `json:"messages"`
	Previous string    `json:"previous,omitempty"`
	Next     string    `json:"next,omitempty"`
}

// MessageError is the structured failure attached to a failed assistant or
// idle turn. Message is provider-supplied and may be shown to operators, but
// callers must not treat it as a secret-free string.
type MessageError struct {
	Type    string `json:"type"`
	Message string `json:"message"`
	Status  int    `json:"status,omitempty"`
}

// ContentPart is a single piece of assistant message content. Text parts carry
// Text; tool parts keep the tool name, call ID, and raw state (status, input,
// output, error) so the browser can render a tool card without the agent
// interpreting provider-specific shapes.
type ContentPart struct {
	Type   string                 `json:"type"`
	Text   string                 `json:"text,omitempty"`
	Tool   string                 `json:"tool,omitempty"`
	CallID string                 `json:"callID,omitempty"`
	Name   string                 `json:"name,omitempty"`
	ID     string                 `json:"id,omitempty"`
	State  json.RawMessage        `json:"state,omitempty"`
	Timing *messaging.EventTiming `json:"timing,omitempty"`

	partTime    *partTimeWire
	stateStatus string
	stateTime   stateTimeWire
}

// partTimeWire 是 OpenCode part 顶层 time 的形状。
type partTimeWire struct {
	Created   int64 `json:"created"`
	Ran       int64 `json:"ran"`
	Completed int64 `json:"completed"`
}

// stateTimeWire 是 tool part state.time 的形状。
type stateTimeWire struct {
	Start int64 `json:"start"`
	End   int64 `json:"end"`
}

// UnmarshalJSON keeps raw state bytes and any input timing while extracting
// part-level time and state metadata for message-level timing projection.
func (p *ContentPart) UnmarshalJSON(data []byte) error {
	var wire struct {
		Type   string                 `json:"type"`
		Text   string                 `json:"text"`
		Tool   string                 `json:"tool"`
		CallID string                 `json:"callID"`
		Name   string                 `json:"name"`
		ID     string                 `json:"id"`
		State  json.RawMessage        `json:"state"`
		Timing *messaging.EventTiming `json:"timing"`
		Time   *partTimeWire          `json:"time"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	p.Type = wire.Type
	p.Text = wire.Text
	p.Tool = wire.Tool
	p.CallID = wire.CallID
	p.Name = wire.Name
	p.ID = wire.ID
	p.State = wire.State
	p.Timing = wire.Timing
	p.partTime = wire.Time
	p.stateStatus = ""
	p.stateTime = stateTimeWire{}
	if len(wire.State) > 0 {
		var meta struct {
			Status string         `json:"status"`
			Time   *stateTimeWire `json:"time"`
		}
		if err := json.Unmarshal(wire.State, &meta); err == nil {
			p.stateStatus = meta.Status
			if meta.Time != nil {
				p.stateTime = *meta.Time
			}
		}
	}
	return nil
}

// Event is one frame from the OpenCode event feed. Type is the event name and
// Data keeps the payload undecoded so the caller decides which fields matter.
// SessionID is lifted out of data.sessionID because v2 does not put it at the
// top level; session-less events leave it empty.
type Event struct {
	ID        string                 `json:"id,omitempty"`
	Type      string                 `json:"type"`
	SessionID string                 `json:"sessionID,omitempty"`
	Data      json.RawMessage        `json:"data,omitempty"`
	Timing    *messaging.EventTiming `json:"timing,omitempty"`
}

// FileDiff is one changed file in a session turn diff. Patch is a unified diff;
// Status is "added", "deleted", or "modified".
type FileDiff struct {
	File      string `json:"file"`
	Patch     string `json:"patch"`
	Additions int    `json:"additions"`
	Deletions int    `json:"deletions"`
	Status    string `json:"status"`
}

// FileInfo is one direct child returned by the OpenCode file list. Directories
// end with a slash; the Type is "file" or "directory".
type FileInfo struct {
	Path string `json:"path"`
	Type string `json:"type"`
}

// FileContent is raw bytes read from a workspace file. Size is the total file
// size when known; Truncated reports that maxBytes cut the body short.
type FileContent struct {
	Data        []byte
	ContentType string
	Size        int64
	Truncated   bool
}

// InterruptResult reports whether an interrupt stopped an active run. An idle
// session returns false rather than an error.
type InterruptResult struct {
	Interrupted bool `json:"interrupted"`
}

// sessionWire mirrors the v2 Session.Info envelope fields this package reads.
type sessionWire struct {
	ID        string `json:"id"`
	ParentID  string `json:"parentID"`
	ProjectID string `json:"projectID"`
	Subpath   string `json:"subpath"`
	Title     string `json:"title"`
	Outcome   string `json:"outcome"`
	// Engine 由 agent 上层填充；写进 wire 投影是为了往返编解码不丢字段。
	Engine   string `json:"engine"`
	Location struct {
		Directory string `json:"directory"`
	} `json:"location"`
	Time struct {
		Created float64 `json:"created"`
		Updated float64 `json:"updated"`
		Busy    float64 `json:"busy"`
		Idle    float64 `json:"idle"`
	} `json:"time"`
	Model  *ModelRef    `json:"model"`
	Fork   *SessionFork `json:"fork,omitempty"`
	Cost   *Money       `json:"cost"`
	Tokens *TokenUsage  `json:"tokens"`
}

// UnmarshalJSON accepts the nested v2 shape and flattens it for callers.
func (s *Session) UnmarshalJSON(data []byte) error {
	var wire sessionWire
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	s.ID = wire.ID
	s.ParentID = wire.ParentID
	s.Directory = wire.Location.Directory
	s.ProjectID = wire.ProjectID
	s.Subpath = wire.Subpath
	s.Title = wire.Title
	s.Model = wire.Model
	s.Outcome = wire.Outcome
	s.Engine = wire.Engine
	s.StateKnown = true
	s.Fork = wire.Fork
	s.Cost = wire.Cost
	s.Tokens = wire.Tokens
	if wire.Time.Updated > 0 {
		s.UpdatedAt = time.UnixMilli(int64(wire.Time.Updated)).UTC()
	}
	if wire.Time.Created > 0 {
		s.CreatedAt = time.UnixMilli(int64(wire.Time.Created)).UTC()
	}
	// busy > idle 表示最近一次执行开始后还没有回到空闲；新会话两者都是 0，
	// 自然视为未运行。
	s.Running = wire.Time.Busy > wire.Time.Idle
	return nil
}

// messageWire mirrors the union message shape: user turns carry "text",
// assistant turns carry "content", and idle turns carry "outcome".
type messageWire struct {
	ID      string        `json:"id"`
	Type    string        `json:"type"`
	Text    string        `json:"text"`
	Content []ContentPart `json:"content"`
	Finish  string        `json:"finish"`
	Outcome string        `json:"outcome"`
	Error   *MessageError `json:"error"`
	Time    *MessageTime  `json:"time"`
	Cost    *Money        `json:"cost"`
	Tokens  *TokenUsage   `json:"tokens"`
	Model   *ModelRef     `json:"model"`
	TurnID  string        `json:"turnID"`
}

// UnmarshalJSON projects the union into the flat Message shape.
func (m *Message) UnmarshalJSON(data []byte) error {
	var wire messageWire
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	m.ID = wire.ID
	m.Role = wire.Type
	m.Text = wire.Text
	m.Parts = wire.Content
	m.Finish = wire.Finish
	m.Outcome = wire.Outcome
	m.Error = wire.Error
	m.Time = wire.Time
	m.Cost = wire.Cost
	m.Tokens = wire.Tokens
	m.Model = wire.Model
	m.TurnID = wire.TurnID
	reasoningOrdinal, textOrdinal := 0, 0
	for i := range wire.Content {
		part := &wire.Content[i]
		if part.Type == "text" {
			m.Text += part.Text
		}
		// OpenCode v2 names tool parts with `name` and `id`; normalize to the
		// stable Tool/CallID fields so consumers do not depend on provider shape.
		if part.Tool == "" {
			part.Tool = part.Name
		}
		if part.CallID == "" {
			part.CallID = part.ID
		}
		if m.Role == "assistant" && part.Timing == nil {
			part.Timing = projectPartTiming(m.ID, part, &reasoningOrdinal, &textOrdinal)
		}
	}
	return nil
}

// projectPartTiming builds the normalized Timing span for one assistant content part.
func projectPartTiming(messageID string, part *ContentPart, reasoningOrdinal, textOrdinal *int) *messaging.EventTiming {
	var timing messaging.EventTiming
	switch part.Type {
	case "reasoning":
		timing = messaging.EventTiming{
			Kind:     messaging.TimingKindReasoning,
			ID:       messaging.PartTimingID(messageID, messaging.TimingKindReasoning, *reasoningOrdinal),
			ParentID: messageID,
		}
		*reasoningOrdinal = *reasoningOrdinal + 1
	case "text":
		timing = messaging.EventTiming{
			Kind:     messaging.TimingKindText,
			ID:       messaging.PartTimingID(messageID, messaging.TimingKindText, *textOrdinal),
			ParentID: messageID,
		}
		*textOrdinal = *textOrdinal + 1
	case "tool":
		timing = messaging.EventTiming{
			Kind:     messaging.TimingKindTool,
			ID:       part.CallID,
			ParentID: messageID,
			Category: messaging.ToolCategory(part.Tool),
		}
	default:
		return nil
	}
	timing.StartedAt, timing.CompletedAt = partTimingBounds(part)
	timing.Status = partTimingStatus(part.stateStatus, timing.StartedAt, timing.CompletedAt)
	timing.Source = messaging.TimingSourceEngine
	normalized := messaging.NormalizeTiming(timing)
	return &normalized
}

// partTimingBounds 取工具 state.time 优先、其次 part 顶层 time 的起止时间。
func partTimingBounds(part *ContentPart) (int64, int64) {
	var started, completed int64
	if part.partTime != nil {
		started, completed = part.partTime.Created, part.partTime.Completed
	}
	if part.Type == "tool" {
		if part.stateTime.Start > 0 {
			started = part.stateTime.Start
		}
		if part.stateTime.End > 0 {
			completed = part.stateTime.End
		}
	}
	return started, completed
}

// partTimingStatus maps OpenCode state.status to the shared timing status set.
func partTimingStatus(stateStatus string, startedAt, completedAt int64) string {
	switch strings.ToLower(strings.TrimSpace(stateStatus)) {
	case "error":
		return messaging.TimingStatusFailed
	case "running", "streaming", "pending":
		return messaging.TimingStatusRunning
	case "completed", "done":
		return messaging.TimingStatusCompleted
	case "":
		if completedAt > 0 {
			return messaging.TimingStatusCompleted
		}
		if startedAt > 0 {
			return messaging.TimingStatusRunning
		}
		return messaging.TimingStatusUnknown
	default:
		return messaging.TimingStatusUnknown
	}
}

// eventWire mirrors the v2 event envelope. The event ID is used for
// correlation; it is not a replay cursor (see the I0 findings).
type eventWire struct {
	ID     string                 `json:"id"`
	Type   string                 `json:"type"`
	Data   json.RawMessage        `json:"data"`
	Timing *messaging.EventTiming `json:"timing,omitempty"`
}

// UnmarshalJSON lifts data.sessionID to the top level.
func (e *Event) UnmarshalJSON(data []byte) error {
	var wire eventWire
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	e.ID = wire.ID
	e.Type = wire.Type
	e.Data = wire.Data
	e.Timing = wire.Timing
	if len(wire.Data) > 0 {
		var meta struct {
			SessionID string `json:"sessionID"`
		}
		if err := json.Unmarshal(wire.Data, &meta); err == nil {
			e.SessionID = meta.SessionID
		}
		// form.* 把会话归属放在 data.form.sessionID；没有这层 fallback，
		// 控制面收到的表单事件没有 session，推送与按会话过滤都会失效。
		if e.SessionID == "" {
			var formMeta struct {
				Form struct {
					SessionID string `json:"sessionID"`
				} `json:"form"`
			}
			if err := json.Unmarshal(wire.Data, &formMeta); err == nil {
				e.SessionID = formMeta.Form.SessionID
			}
		}
	}
	return nil
}

// FormOption 是 string / multiselect 字段的一个可选项。
type FormOption struct {
	Value       string `json:"value"`
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

// FormWhen 描述字段的显示条件；全部满足时字段才 active。
type FormWhen struct {
	Key   string `json:"key"`
	Op    string `json:"op"` // eq | neq
	Value any    `json:"value"`
}

// FormField 是一个表单字段。不同 type 只使用其中一部分字段。
type FormField struct {
	Key         string       `json:"key"`
	Type        string       `json:"type"`
	Title       string       `json:"title,omitempty"`
	Description string       `json:"description,omitempty"`
	Required    bool         `json:"required,omitempty"`
	Hidden      bool         `json:"hidden,omitempty"`
	When        []FormWhen   `json:"when,omitempty"`
	Format      string       `json:"format,omitempty"`
	Placeholder string       `json:"placeholder,omitempty"`
	MinLength   *int         `json:"minLength,omitempty"`
	MaxLength   *int         `json:"maxLength,omitempty"`
	MinItems    *int         `json:"minItems,omitempty"`
	MaxItems    *int         `json:"maxItems,omitempty"`
	Minimum     *float64     `json:"minimum,omitempty"`
	Maximum     *float64     `json:"maximum,omitempty"`
	Default     any          `json:"default,omitempty"`
	Options     []FormOption `json:"options,omitempty"`
	Custom      bool         `json:"custom,omitempty"`
	URL         string       `json:"url,omitempty"`
}

// FormInfo 是 OpenCode 的一张 pending 表单。
type FormInfo struct {
	ID        string          `json:"id"`
	SessionID string          `json:"sessionID"`
	Title     string          `json:"title"`
	Metadata  json.RawMessage `json:"metadata,omitempty"`
	Fields    []FormField     `json:"fields"`
	// Directory 只由 form.global_list 填充，OpenCode 响应里没有。
	Directory string `json:"directory,omitempty"`
}

// Skill 是控制面选择器需要的技能元数据。正文（content）刻意不解析：
// 列表只需要 id/name/description，把整段技能正文转发到浏览器既慢又没必要。
type Skill struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

// SkillRef 是随 prompt 提交的技能引用；正文由 OpenCode 按 id 加载。
// mention 是可选的展示偏移，控制面不依赖它，所以只传 id。
type SkillRef struct {
	ID string `json:"id"`
}

// Command 是可执行的斜杠命令元数据。
type Command struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}
