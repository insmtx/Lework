package dsh

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"github.com/insmtx/lework/backend/internal/agentd/opencode"
	"github.com/insmtx/lework/backend/pkg/messaging"
)

// pageRecord 是 session/page 的一条记录；只有 event 记录承载消息。
type pageRecord struct {
	Type  string    `json:"type"`
	Event wireEvent `json:"event"`
}

// wireEvent 是记录里的事件信封，data 才是事件载荷。
type wireEvent struct {
	Type string          `json:"type"`
	Seq  int             `json:"seq"`
	Time int64           `json:"time"`
	Data json.RawMessage `json:"data"`
}

// messageEventData 兼容两种消息载荷：assistant/message 把消息包在 message 里，
// 真实 DSH 的 user/message 直接把消息放在 data 上。
type messageEventData struct {
	Turn        int             `json:"turn"`
	Step        int             `json:"step"`
	Message     messageBody     `json:"message"`
	ID          string          `json:"id"`
	Content     []contentBlock  `json:"content"`
	Usage       *assistantUsage `json:"usage"`
	Stream      []streamRecord  `json:"stream"`
	Interrupted bool            `json:"interrupted"`
}

type messageBody struct {
	ID      string         `json:"id"`
	Content []contentBlock `json:"content"`
	Source  messageSource  `json:"source"`
}

type messageSource struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
}

type assistantUsage struct {
	InputTokens  int64 `json:"inputTokens"`
	OutputTokens int64 `json:"outputTokens"`
	Reasoning    int64 `json:"reasoningTokens"`
	CacheRead    int64 `json:"cacheReadTokens"`
	CacheWrite   int64 `json:"cacheWriteTokens"`
}

type streamRecord struct {
	Type  string `json:"type"`
	Time  int64  `json:"time"`
	Time0 int64  `json:"time0"`
}

// body 返回实际消息体；有 wrapped 的 message 时以它为准。
func (d messageEventData) body() messageBody {
	if d.Message.ID != "" || len(d.Message.Content) > 0 {
		return d.Message
	}
	return messageBody{ID: d.ID, Content: d.Content}
}

// contentBlock 只取渲染需要的块；reasoning/thinking 保留为 reasoning part，
// image 以占位文本展示。
type contentBlock struct {
	Type     string `json:"type"`
	Text     string `json:"text"`
	Thinking string `json:"thinking"`
}

type toolCallData struct {
	Turn      int    `json:"turn"`
	Step      int    `json:"step"`
	CallID    string `json:"callId"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type toolResultData struct {
	Turn    int    `json:"turn"`
	Step    int    `json:"step"`
	CallID  string `json:"callId"`
	Message struct {
		Content    []contentBlock `json:"content"`
		ToolCallID string         `json:"toolCallId"`
		IsError    bool           `json:"isError"`
	} `json:"message"`
	Error json.RawMessage `json:"error"`
}

// callID 优先读 data.callId，真实载荷把它放在 message.toolCallId。
func (d toolResultData) callID() string {
	if d.CallID != "" {
		return d.CallID
	}
	return d.Message.ToolCallID
}

// pendingCall 记录工具调用及其出现时最近的 assistant 消息下标，供
// turn/step 对不上时回退挂载；没有 assistant 消息时为 -1。
type pendingCall struct {
	toolCallData
	fallback int
	calledAt int64
}

// pendingResult 记录工具结果及其完成时间与状态，供工具 part 的 Timing 使用。
type pendingResult struct {
	result      toolResultData
	completedAt int64
	status      string
}

// turnStep 是工具挂载的归属键：同一 turn/step 的 assistant 消息。
type turnStep struct {
	turn int
	step int
}

// toolState 是 ContentPart.State 的载荷，保持前端已有的工具卡状态结构。
type toolState struct {
	Status string `json:"status"`
	Input  any    `json:"input"`
	Output string `json:"output"`
	Error  string `json:"error"`
}

// PageRecords 把 session/page 的记录转成按时间正序的消息。
//
// DSH 的 paginate 从 throughSeq/beforeSeq 向前计数后执行 events[cut:end]，
// 所以一页是最新窗口且按升序返回。limit 大于零时保留最新的 limit 条，
// 从头部丢弃，输出顺序仍与输入一致。turn/step 对不上的工具调用挂到
// 最近一条 assistant 消息，没有则丢弃。
func PageRecords(sessionID string, records []json.RawMessage, limit int) (opencode.MessagePage, error) {
	messages := make([]opencode.Message, 0, len(records))
	assistantIndex := make(map[turnStep]int)
	calls := make([]pendingCall, 0)
	results := make(map[string]pendingResult)
	lastAssistant := -1
	stepStart := int64(0)

	for _, raw := range records {
		var rec pageRecord
		if err := json.Unmarshal(raw, &rec); err != nil {
			return opencode.MessagePage{}, fmt.Errorf("decode dsh session/page record: %w", err)
		}
		if rec.Type != "event" {
			continue
		}
		switch rec.Event.Type {
		case "turn/start", "step/start":
			if rec.Event.Time > 0 {
				stepStart = rec.Event.Time
			}
		case "user/message", "assistant/message":
			var data messageEventData
			if err := json.Unmarshal(rec.Event.Data, &data); err != nil {
				return opencode.MessagePage{}, fmt.Errorf("decode dsh %s data: %w", rec.Event.Type, err)
			}
			body := data.body()
			id := body.ID
			if id == "" {
				id = fmt.Sprintf("%s:%d", sessionID, rec.Event.Seq)
			}
			message := opencode.Message{ID: id, Role: "user", Text: joinText(body.Content)}
			if rec.Event.Type == "assistant/message" {
				message.Role = "assistant"
				lastAssistant = len(messages)
				assistantIndex[turnStep{turn: data.Turn, step: data.Step}] = lastAssistant
				created, completed := int64(0), int64(0)
				if rec.Event.Time > 0 && !data.Interrupted {
					created = earliestStreamTime(data.Stream)
					if created <= 0 {
						created = stepStart
					}
					if created <= 0 || created > rec.Event.Time {
						created = rec.Event.Time
					}
					completed = rec.Event.Time
					message.Time = &opencode.MessageTime{Created: created, Completed: completed}
					if data.Usage != nil {
						message.Tokens = &opencode.TokenUsage{
							Input:      data.Usage.InputTokens,
							Output:     data.Usage.OutputTokens,
							Reasoning:  data.Usage.Reasoning,
							CacheRead:  data.Usage.CacheRead,
							CacheWrite: data.Usage.CacheWrite,
						}
					}
					if body.Source.Model != "" {
						message.Model = &opencode.ModelRef{
							ProviderID: body.Source.Provider,
							ID:         body.Source.Model,
						}
					}
				}
				message.Parts = contentParts(body.Content, id, created, completed)
				stepStart = 0
			} else if rec.Event.Time > 0 {
				message.Time = &opencode.MessageTime{Created: rec.Event.Time}
			}
			messages = append(messages, message)

		case "tool/call":
			var call toolCallData
			if err := json.Unmarshal(rec.Event.Data, &call); err != nil {
				return opencode.MessagePage{}, fmt.Errorf("decode dsh tool/call data: %w", err)
			}
			calls = append(calls, pendingCall{toolCallData: call, fallback: lastAssistant, calledAt: rec.Event.Time})

		case "tool/result":
			var result toolResultData
			if err := json.Unmarshal(rec.Event.Data, &result); err != nil {
				return opencode.MessagePage{}, fmt.Errorf("decode dsh tool/result data: %w", err)
			}
			status := messaging.TimingStatusCompleted
			if hasToolError(result.Error) || result.Message.IsError {
				status = messaging.TimingStatusFailed
			}
			results[result.callID()] = pendingResult{
				result:      result,
				completedAt: rec.Event.Time,
				status:      status,
			}
		}
	}

	for _, call := range calls {
		index := call.fallback
		ok := index >= 0
		if call.Turn != 0 || call.Step != 0 {
			if matched, found := assistantIndex[turnStep{turn: call.Turn, step: call.Step}]; found {
				index, ok = matched, true
			}
		}
		if !ok {
			continue
		}
		part := opencode.ContentPart{
			Type:   "tool",
			Tool:   call.Name,
			Name:   call.Name,
			CallID: call.CallID,
		}
		state := toolState{Status: "running", Input: parseArguments(call.Arguments)}
		timingStatus := messaging.TimingStatusRunning
		var completedAt int64
		if result, ok := results[call.CallID]; ok {
			state.Output = joinText(result.result.Message.Content)
			state.Error = errorText(result.result.Error)
			timingStatus = result.status
			completedAt = result.completedAt
			if result.status == messaging.TimingStatusFailed {
				state.Status = "error"
			} else {
				state.Status = "completed"
			}
		}
		encoded, err := json.Marshal(state)
		if err != nil {
			return opencode.MessagePage{}, fmt.Errorf("encode dsh tool state: %w", err)
		}
		part.State = encoded
		part.Timing = toolTiming(
			messages[index].ID,
			call.CallID,
			call.Name,
			call.calledAt,
			completedAt,
			timingStatus,
		)
		messages[index].Parts = append(messages[index].Parts, part)
	}

	// paginate 从游标向前取页（events[cut:end]），因此截掉头部保留最新一段，
	// 输出保持输入已有的升序。
	if limit > 0 && len(messages) > limit {
		messages = messages[len(messages)-limit:]
	}
	return opencode.MessagePage{Messages: messages}, nil
}

// earliestStreamTime 取助手流里最早的块时间；没有流记录时返回 0。
func earliestStreamTime(records []streamRecord) int64 {
	var earliest int64
	for _, record := range records {
		at := record.Time
		if at <= 0 {
			at = record.Time0
		}
		if at > 0 && (earliest == 0 || at < earliest) {
			earliest = at
		}
	}
	return earliest
}

// imagePlaceholder 是 DSH 图片块的文本占位：首版不渲染图片，但不能静默丢弃。
const imagePlaceholder = "[图片]"

// textParts 保留文本块顺序，不附加消息时间；用于无需时间窗的调用方。
func textParts(blocks []contentBlock) []opencode.ContentPart {
	return contentParts(blocks, "", 0, 0)
}

// contentParts 保留文本/思考/图片块顺序并生成 ordinal Timing；工具 part
// 随后由调用方追加。msgID 为空时不生成 Timing，避免给匿名消息伪造 part ID。
func contentParts(blocks []contentBlock, msgID string, created, completed int64) []opencode.ContentPart {
	parts := make([]opencode.ContentPart, 0, len(blocks))
	reasoningOrdinal, textOrdinal := 0, 0
	for _, block := range blocks {
		switch {
		case block.Type == "text" && block.Text != "":
			part := opencode.ContentPart{Type: "text", Text: block.Text}
			if msgID != "" {
				part.Timing = partTiming(msgID, messaging.TimingKindText, textOrdinal, created, completed)
				textOrdinal++
			}
			parts = append(parts, part)
		case block.Type == "reasoning" || block.Type == "thinking":
			text := block.Text
			if text == "" {
				text = block.Thinking
			}
			if text == "" {
				continue
			}
			part := opencode.ContentPart{Type: "reasoning", Text: text}
			if msgID != "" {
				part.Timing = partTiming(msgID, messaging.TimingKindReasoning, reasoningOrdinal, created, completed)
				reasoningOrdinal++
			}
			parts = append(parts, part)
		case block.Type == "image":
			part := opencode.ContentPart{Type: "text", Text: imagePlaceholder}
			if msgID != "" {
				part.Timing = partTiming(msgID, messaging.TimingKindText, textOrdinal, created, completed)
				textOrdinal++
			}
			parts = append(parts, part)
		}
	}
	return parts
}

// partTiming 生成 assistant 文本/思考 part 的时序；只有消息时间窗存在时才标
// engine 时间和 completed，否则保持 unknown 不猜时间。
func partTiming(
	messageID string,
	kind messaging.TimingKind,
	ordinal int,
	startedAt, completedAt int64,
) *messaging.EventTiming {
	timing := messaging.EventTiming{
		Kind:        kind,
		ID:          messaging.PartTimingID(messageID, kind, ordinal),
		ParentID:    messageID,
		StartedAt:   startedAt,
		CompletedAt: completedAt,
	}
	switch {
	case completedAt > 0:
		timing.Status = messaging.TimingStatusCompleted
	case startedAt > 0:
		timing.Status = messaging.TimingStatusRunning
	default:
		timing.Status = messaging.TimingStatusUnknown
	}
	if startedAt > 0 || completedAt > 0 {
		timing.Source = messaging.TimingSourceEngine
	}
	normalized := messaging.NormalizeTiming(timing)
	return &normalized
}

// toolTiming 生成工具 part 的时序；缺少起止时间时保留状态但不补 0 时长。
func toolTiming(
	parentID, callID, name string,
	startedAt, completedAt int64,
	status string,
) *messaging.EventTiming {
	timing := messaging.EventTiming{
		Kind:        messaging.TimingKindTool,
		ID:          callID,
		ParentID:    parentID,
		Category:    messaging.ToolCategory(name),
		StartedAt:   startedAt,
		CompletedAt: completedAt,
		Status:      status,
	}
	if startedAt > 0 || completedAt > 0 {
		timing.Source = messaging.TimingSourceEngine
	}
	normalized := messaging.NormalizeTiming(timing)
	return &normalized
}

// joinText 拼接内容里的 text 块。
func joinText(blocks []contentBlock) string {
	var b strings.Builder
	for _, block := range blocks {
		switch block.Type {
		case "text":
			b.WriteString(block.Text)
		case "image":
			b.WriteString(imagePlaceholder)
		}
	}
	return b.String()
}

// parseArguments 把工具参数解析成对象，前端工具卡按字段渲染；非法 JSON 保留原文。
func parseArguments(arguments string) any {
	if arguments == "" {
		return nil
	}
	var input any
	if err := json.Unmarshal([]byte(arguments), &input); err != nil {
		return arguments
	}
	return input
}

// hasToolError 判断 error 是否真的表示失败：null、空串和空对象视为没有错误。
func hasToolError(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return false
	}
	var text string
	if err := json.Unmarshal(trimmed, &text); err == nil {
		return text != ""
	}
	var detail struct {
		Name   string `json:"name"`
		Code   string `json:"code"`
		Reason string `json:"reason"`
	}
	if err := json.Unmarshal(trimmed, &detail); err == nil {
		return detail.Name != "" || detail.Code != "" || detail.Reason != ""
	}
	return true
}

// errorText 把 tool/result 的 error 归一化成展示文本：字符串原样返回，
// 对象取 reason，退化到 name/code。
func errorText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var text string
	if err := json.Unmarshal(raw, &text); err == nil {
		return text
	}
	var detail struct {
		Name   string `json:"name"`
		Code   string `json:"code"`
		Reason string `json:"reason"`
	}
	if err := json.Unmarshal(raw, &detail); err == nil {
		switch {
		case detail.Reason != "":
			return detail.Reason
		case detail.Name != "":
			return detail.Name
		case detail.Code != "":
			return detail.Code
		default:
			// 空对象表示没有失败信息，不要回显 "{}"。
			return ""
		}
	}
	return string(raw)
}

// BuildFileDiffs 把 summary + 每个文件的 diff 按索引拼成 FileDiff。
// summary.Files 与 diffs 由同一 changes.summary 顺序产出，长度应一致；
// 缺 diff 的文件仍返回条目，只是没有 patch。
func BuildFileDiffs(summary ChangesSummary, diffs []ChangesDiff) []opencode.FileDiff {
	out := make([]opencode.FileDiff, 0, len(summary.Files))
	for i, file := range summary.Files {
		display := file.Display
		if display == "" {
			display = file.Path
		}
		diff := opencode.FileDiff{
			File:      display,
			Additions: file.Added,
			Deletions: file.Deleted,
			Status:    changeStatus(file),
		}
		// summary 没有 before/after，二进制或超限文件也不生成 patch。
		if i < len(diffs) && !file.Binary && !file.Oversized && diffs[i].Kind == "text" {
			diff.Patch = textPatch(display, diffs[i].Hunks)
		}
		out = append(out, diff)
	}
	return out
}

// changeStatus 用增删行数推断状态；两者都有或都为零时视为 modified。
func changeStatus(file ChangesFile) string {
	switch {
	case file.Added > 0 && file.Deleted == 0:
		return "added"
	case file.Deleted > 0 && file.Added == 0:
		return "deleted"
	default:
		return "modified"
	}
}

// textPatch 按 unified diff 拼出单个文件的 patch。
func textPatch(file string, hunks []DiffHunk) string {
	if len(hunks) == 0 {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "--- a/%s\n+++ b/%s\n", file, file)
	for _, hunk := range hunks {
		fmt.Fprintf(&b, "@@ -%d,%d +%d,%d @@\n", hunk.OldStart, hunk.OldLines, hunk.NewStart, hunk.NewLines)
		for _, line := range hunk.Lines {
			b.WriteString(line)
			b.WriteByte('\n')
		}
	}
	return b.String()
}

// SessionItemToSession 映射列表项；Engine 由调用方填。
func SessionItemToSession(item SessionListItem) opencode.Session {
	return opencode.Session{
		ID:        item.ID,
		Directory: item.Cwd,
		Title:     item.Title,
		ParentID:  item.ParentID,
		UpdatedAt: item.UpdatedAt,
		Model:     item.Model,
	}
}

// frameEnvelope 只解外层 type；其余字段按 type 分支再解，避免 emit 的
// event 是字符串、follow 的 event 是对象时互相干扰。
type frameEnvelope struct {
	Type  string          `json:"type"`
	Value json.RawMessage `json:"value"`
}

// FrameTranslator 把 $events / follow 的帧翻译成控制面事件，并在 attempt 内
// 维护 text/reasoning 的 ordinal 分配以对齐历史投影；状态仅属于当前实例。
type FrameTranslator struct {
	mu       sync.Mutex
	attempts map[string]*attemptOrdinals
}

type attemptOrdinals struct {
	textNext        int
	reasoningNext   int
	textChunks      map[int]int
	reasoningChunks map[int]int
}

// NewFrameTranslator 创建独立的帧翻译器，避免不同会话流共享 attempt 状态。
func NewFrameTranslator() *FrameTranslator {
	return &FrameTranslator{attempts: make(map[string]*attemptOrdinals)}
}

// Translate 把一帧翻译成零个或多个控制面事件。
func (t *FrameTranslator) Translate(frame json.RawMessage) []opencode.Event {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.translateLocked(frame)
}

func (t *FrameTranslator) translateLocked(frame json.RawMessage) []opencode.Event {
	var envelope frameEnvelope
	if err := json.Unmarshal(frame, &envelope); err != nil {
		return nil
	}
	switch envelope.Type {
	case "item":
		return t.translateLocked(envelope.Value)
	case "event":
		var value followValue
		if err := json.Unmarshal(frame, &value); err != nil {
			return nil
		}
		return eventSlice(eventFromFollow(value.Event))
	case "assistant-stream":
		var value followValue
		if err := json.Unmarshal(frame, &value); err != nil {
			return nil
		}
		return t.assistantStreamLocked(value.Frame)
	case "emit":
		return eventSlice(eventFromEmit(frame))
	case "waterfall":
		return eventSlice(eventFromWaterfall(frame))
	default:
		return nil
	}
}

// EventFromFrame 把 $events / follow 的一帧翻译成控制面事件。
// 返回 nil 表示这一帧不需要下发（例如 step 内部事件）。
//
// Stream.Next 已经把 item 的 value 解出来，这里同时接受带 item 包装的
// 外层帧和裸 value，调用方不用关心具体读的是哪条流。
func EventFromFrame(frame json.RawMessage) *opencode.Event {
	events := NewFrameTranslator().Translate(frame)
	if len(events) == 0 {
		return nil
	}
	return &events[0]
}

func eventSlice(ev *opencode.Event) []opencode.Event {
	if ev == nil {
		return nil
	}
	return []opencode.Event{*ev}
}

func (t *FrameTranslator) attemptLocked(attemptID string) *attemptOrdinals {
	state, ok := t.attempts[attemptID]
	if !ok {
		state = &attemptOrdinals{
			textChunks:      make(map[int]int),
			reasoningChunks: make(map[int]int),
		}
		t.attempts[attemptID] = state
	}
	return state
}

func (a *attemptOrdinals) assignText(chunkIndex int) int {
	if ordinal, ok := a.textChunks[chunkIndex]; ok {
		return ordinal
	}
	ordinal := a.textNext
	a.textNext++
	a.textChunks[chunkIndex] = ordinal
	return ordinal
}

func (a *attemptOrdinals) assignReasoning(chunkIndex int) int {
	if ordinal, ok := a.reasoningChunks[chunkIndex]; ok {
		return ordinal
	}
	ordinal := a.reasoningNext
	a.reasoningNext++
	a.reasoningChunks[chunkIndex] = ordinal
	return ordinal
}

// followValue 是 follow 的 item value：持久事件或 assistant-stream 帧。
type followValue struct {
	Event followEvent     `json:"event"`
	Frame json.RawMessage `json:"frame"`
}

// emitFrame 是 $events 的 emit 帧，args 由事件名决定字段含义。
type emitFrame struct {
	Event string            `json:"event"`
	Args  []json.RawMessage `json:"args"`
}

// waterfallFrame 是审批与问答共用的 waterfall 帧。
type waterfallFrame struct {
	Event   string          `json:"event"`
	EventID string          `json:"eventId"`
	AgentID string          `json:"agentId"`
	Request json.RawMessage `json:"request"`
}

// assistantFrame 是 assistant-stream 的 start/chunk/end 帧。
type assistantFrame struct {
	Type      string `json:"type"`
	AttemptID string `json:"attemptId"`
	Index     int    `json:"index"`
	Chunk     struct {
		Type  string `json:"type"`
		Index *int   `json:"index"`
		Text  string `json:"text"`
	} `json:"chunk"`
	Outcome struct {
		Kind      string `json:"kind"`
		EventType string `json:"eventType"`
		Seq       int    `json:"seq"`
	} `json:"outcome"`
}

// follow 事件不带会话 id，SessionID 由 Backend 按所属 follow 补；只有
// waterfall 的 agentId 和 emit 的 args 能直接确定会话。
func eventFromEmit(raw json.RawMessage) *opencode.Event {
	var frame emitFrame
	if err := json.Unmarshal(raw, &frame); err != nil || len(frame.Args) == 0 {
		return nil
	}
	switch frame.Event {
	case "api-session/added":
		var item sessionItemWire
		if err := json.Unmarshal(frame.Args[0], &item); err != nil || item.SessionID == "" {
			return nil
		}
		return newEvent("session.created", item.SessionID, sessionCreatedData{
			SessionID: item.SessionID,
			Title:     item.Projections.Values.Title,
			ParentID:  item.ParentSessionID,
		})
	case "api-session/removed":
		id := sessionIDFromArgs(frame.Args)
		if id == "" {
			return nil
		}
		return newEvent("session.deleted", id, sessionEventData{SessionID: id})
	case "api-session/status", "api-session/activity":
		id := sessionIDFromArgs(frame.Args)
		if id == "" {
			return nil
		}
		return newEvent("session.updated", id, sessionEventData{SessionID: id})
	}
	return nil
}

// sessionIDFromArgs 兼容 arg 是会话 id 字符串或 session/list 的 summary 对象。
func sessionIDFromArgs(args []json.RawMessage) string {
	var id string
	if err := json.Unmarshal(args[0], &id); err == nil {
		return id
	}
	var item sessionItemWire
	if err := json.Unmarshal(args[0], &item); err == nil {
		return item.SessionID
	}
	return ""
}

// eventFromWaterfall 处理审批与问答；两者都用 eventId 做请求 id、
// agentId 做会话 id。
func eventFromWaterfall(raw json.RawMessage) *opencode.Event {
	var frame waterfallFrame
	if err := json.Unmarshal(raw, &frame); err != nil {
		return nil
	}
	switch frame.Event {
	case "approval/request":
		var request approvalRequest
		if err := json.Unmarshal(frame.Request, &request); err != nil {
			return nil
		}
		permission := opencode.PermissionRequest{
			ID:        frame.EventID,
			SessionID: frame.AgentID,
			Action:    request.ToolName,
			Message:   request.displayText(),
		}
		switch {
		case request.CallID != "":
			permission.Resources = []string{request.CallID}
		case request.displayText() != "":
			// 没有 callId 时用展示文案占位，审批卡片至少能显示请求对象。
			permission.Resources = []string{request.displayText()}
		}
		return newEvent("permission.asked", frame.AgentID, permission)

	case "user-questions/request":
		var request questionRequest
		if err := json.Unmarshal(frame.Request, &request); err != nil {
			return nil
		}
		return newEvent("form.created", frame.AgentID, formEventData{
			Form: formFromQuestions(frame.EventID, frame.AgentID, request.Questions),
		})
	}
	return nil
}

// approvalRequest 是 approval/request 的 request 载荷。displayReason 是按
// 语言分键的展示文案，审批卡片优先展示它。
type approvalRequest struct {
	ToolName      string            `json:"toolName"`
	CallID        string            `json:"callId"`
	Reason        string            `json:"reason"`
	DisplayReason map[string]string `json:"displayReason"`
}

// displayText 返回展示用的审批说明：优先英文，其次任意非空语言，最后回退 reason。
func (r approvalRequest) displayText() string {
	if text := r.DisplayReason["en"]; text != "" {
		return text
	}
	for _, text := range r.DisplayReason {
		if text != "" {
			return text
		}
	}
	return r.Reason
}

// questionRequest / question 是 user-questions/request 的请求载荷；
// Backend 回复表单时也复用 question 读取原始选项。
type questionRequest struct {
	Questions []question `json:"questions"`
}

type question struct {
	ID          string           `json:"id"`
	Question    string           `json:"question"`
	Detail      string           `json:"detail"`
	Header      string           `json:"header"`
	Options     []questionOption `json:"options"`
	MultiSelect bool             `json:"multiSelect"`
}

type questionOption struct {
	Label       string `json:"label"`
	Value       string `json:"value"`
	Description string `json:"description"`
}

// formEventData 是 form.created 的负载；控制面从 data.form.id 取表单 id。
type formEventData struct {
	Form opencode.FormInfo `json:"form"`
}

// formFromQuestions 按 spec 的问答表单规则把 DSH 问题转成 FormInfo：
// 有 options 用 select/multiselect 并追加一个“其他”自由文本字段，
// 没有 options 就是 text。
func formFromQuestions(eventID, sessionID string, questions []question) opencode.FormInfo {
	form := opencode.FormInfo{
		ID:        eventID,
		SessionID: sessionID,
		Title:     "需要你的回答",
		Fields:    make([]opencode.FormField, 0, len(questions)),
	}
	if len(questions) > 0 && questions[0].Header != "" {
		form.Title = questions[0].Header
	}
	for _, q := range questions {
		field := opencode.FormField{
			Key:         q.ID,
			Type:        "text",
			Title:       q.Question,
			Description: q.Detail,
		}
		if len(q.Options) == 0 {
			form.Fields = append(form.Fields, field)
			continue
		}
		if q.MultiSelect {
			field.Type = "multiselect"
		} else {
			field.Type = "select"
		}
		for _, option := range q.Options {
			field.Options = append(field.Options, opencode.FormOption{
				Value:       option.Label,
				Label:       option.Label,
				Description: option.Description,
			})
		}
		form.Fields = append(form.Fields, field, opencode.FormField{
			Key:   q.ID + "__custom",
			Type:  "text",
			Title: "其他",
		})
	}
	return form
}

// eventFromFollow 处理 session/follow 的持久事件；会话 id 由 Backend 补。
func eventFromFollow(event followEvent) *opencode.Event {
	switch event.Type {
	case "assistant/message":
		return newEvent("session.updated", "", nil)
	case "tool/call":
		var data toolCallData
		if err := json.Unmarshal(event.Data, &data); err != nil {
			return nil
		}
		ev := newEvent("session.tool.called", "", toolEventData{ID: data.CallID, Name: data.Name})
		ev.Timing = engineTimingHint(messaging.EventTiming{
			Kind:      messaging.TimingKindTool,
			ID:        data.CallID,
			Category:  messaging.ToolCategory(data.Name),
			StartedAt: event.Time,
			Status:    messaging.TimingStatusRunning,
		})
		return ev
	case "tool/result":
		// 真实载荷把 callId 放在 message.toolCallId，复用分页侧的兼容读取。
		var data toolResultData
		if err := json.Unmarshal(event.Data, &data); err != nil {
			return nil
		}
		kind := "session.tool.success"
		status := messaging.TimingStatusCompleted
		if hasToolError(data.Error) || data.Message.IsError {
			kind = "session.tool.failed"
			status = messaging.TimingStatusFailed
		}
		id := data.callID()
		ev := newEvent(kind, "", toolEventData{ID: id})
		ev.Timing = engineTimingHint(messaging.EventTiming{
			Kind:        messaging.TimingKindTool,
			ID:          id,
			CompletedAt: event.Time,
			Status:      status,
		})
		return ev
	case "workspace/changes":
		var data struct {
			Turn int `json:"turn"`
		}
		if err := json.Unmarshal(event.Data, &data); err != nil {
			return nil
		}
		return newEvent("session.updated", "", changesEventData{Seq: event.Seq, Turn: data.Turn})
	case "session/title":
		var data struct {
			Title string `json:"title"`
		}
		if err := json.Unmarshal(event.Data, &data); err != nil {
			return nil
		}
		return newEvent("session.updated", "", sessionTitleData{Title: data.Title})
	case "turn/start":
		ev := newEvent("session.execution.started", "", nil)
		ev.Timing = engineTimingHint(messaging.EventTiming{
			Kind:      messaging.TimingKindExecution,
			StartedAt: event.Time,
			Status:    messaging.TimingStatusRunning,
		})
		return ev
	case "turn/end":
		var data struct {
			Reason struct {
				Kind string `json:"kind"`
			} `json:"reason"`
		}
		if err := json.Unmarshal(event.Data, &data); err != nil {
			return nil
		}
		kind := turnEndEventType(data.Reason.Kind)
		if kind == "" {
			return nil
		}
		ev := newEvent(kind, "", nil)
		ev.Timing = engineTimingHint(messaging.EventTiming{
			Kind:        messaging.TimingKindExecution,
			CompletedAt: event.Time,
			Status:      executionTimingStatus(kind),
		})
		return ev
	default:
		// step/* 与 assistant/attempt 是 attempt 内部事件，前端不消费。
		return nil
	}
}

// engineTimingHint 只在事件真的带引擎时间时返回 hint；缺时间时返回 nil，
// 由归一化器按到达时间派生 derived span。
func engineTimingHint(timing messaging.EventTiming) *messaging.EventTiming {
	if timing.StartedAt <= 0 && timing.CompletedAt <= 0 {
		return nil
	}
	timing.Source = messaging.TimingSourceEngine
	normalized := messaging.NormalizeTiming(timing)
	return &normalized
}

// executionTimingStatus 把执行终态事件映射为 Timing 状态。
func executionTimingStatus(eventType string) string {
	switch eventType {
	case "session.execution.succeeded":
		return messaging.TimingStatusCompleted
	case "session.execution.interrupted":
		return messaging.TimingStatusInterrupted
	case "session.execution.failed":
		return messaging.TimingStatusFailed
	default:
		return messaging.TimingStatusUnknown
	}
}

// followEvent 是 follow item 里的持久事件信封。
type followEvent struct {
	Type string          `json:"type"`
	Seq  int             `json:"seq"`
	Time int64           `json:"time"`
	Data json.RawMessage `json:"data"`
}

// turnEndEventType 把 turn/end 的 reason.kind 映射成控制面执行结果。
func turnEndEventType(kind string) string {
	switch kind {
	case "completed", "forked":
		return "session.execution.succeeded"
	case "aborted", "interrupted":
		return "session.execution.interrupted"
	case "error", "blocked", "max-tokens":
		return "session.execution.failed"
	default:
		return ""
	}
}

// assistantStreamLocked 处理流式增量；start 每个 attempt 一次。
func (t *FrameTranslator) assistantStreamLocked(raw json.RawMessage) []opencode.Event {
	var frame assistantFrame
	if err := json.Unmarshal(raw, &frame); err != nil {
		return nil
	}
	switch frame.Type {
	case "start":
		t.attempts[frame.AttemptID] = &attemptOrdinals{
			textChunks:      make(map[int]int),
			reasoningChunks: make(map[int]int),
		}
		return eventSlice(newEvent("session.execution.started", "", nil))
	case "chunk":
		state := t.attemptLocked(frame.AttemptID)
		chunkIndex := frame.Index
		if frame.Chunk.Index != nil {
			chunkIndex = *frame.Chunk.Index
		}
		delta := textDeltaData{
			AssistantMessageID: frame.AttemptID,
			Delta:              frame.Chunk.Text,
		}
		switch frame.Chunk.Type {
		case "text-delta":
			delta.Ordinal = state.assignText(chunkIndex)
			return eventSlice(newEvent("session.text.delta", "", delta))
		case "reasoning-delta":
			delta.Ordinal = state.assignReasoning(chunkIndex)
			return eventSlice(newEvent("session.reasoning.delta", "", delta))
		}
		return nil
	case "end":
		state := t.attempts[frame.AttemptID]
		delete(t.attempts, frame.AttemptID)
		if frame.Outcome.Kind == "abandoned" {
			return eventSlice(newEvent("session.execution.failed", "", nil))
		}
		if frame.Outcome.Kind != "committed" || frame.Outcome.EventType != "assistant/message" {
			return nil
		}
		if state == nil || (state.textNext == 0 && state.reasoningNext == 0) {
			return eventSlice(newEvent("session.text.ended", "", textEndedData{
				AssistantMessageID: frame.AttemptID,
				Ordinal:            0,
			}))
		}
		events := make([]opencode.Event, 0, state.textNext+state.reasoningNext)
		for ordinal := 0; ordinal < state.textNext; ordinal++ {
			if ev := newEvent("session.text.ended", "", textEndedData{
				AssistantMessageID: frame.AttemptID,
				Ordinal:            ordinal,
			}); ev != nil {
				events = append(events, *ev)
			}
		}
		for ordinal := 0; ordinal < state.reasoningNext; ordinal++ {
			if ev := newEvent("session.reasoning.ended", "", textEndedData{
				AssistantMessageID: frame.AttemptID,
				Ordinal:            ordinal,
			}); ev != nil {
				events = append(events, *ev)
			}
		}
		return events
	default:
		return nil
	}
}

// 控制面已消费的事件载荷，字段名沿用 OpenCode 的既有约定。
type toolEventData struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
}

type sessionEventData struct {
	SessionID string `json:"sessionID,omitempty"`
}

type sessionCreatedData struct {
	SessionID string `json:"sessionID"`
	Title     string `json:"title,omitempty"`
	ParentID  string `json:"parentID,omitempty"`
}

type sessionTitleData struct {
	SessionID string `json:"sessionID,omitempty"`
	Title     string `json:"title"`
}

type changesEventData struct {
	SessionID string `json:"sessionID,omitempty"`
	Seq       int    `json:"seq"`
	Turn      int    `json:"turn"`
}

type textDeltaData struct {
	AssistantMessageID string `json:"assistantMessageID"`
	Ordinal            int    `json:"ordinal"`
	Delta              string `json:"delta"`
}

type textEndedData struct {
	AssistantMessageID string `json:"assistantMessageID"`
	Ordinal            int    `json:"ordinal"`
}

// newEvent 用闭包结构体编码载荷；marshal 失败只会是编程错误，返回 nil 跳过该帧。
func newEvent(kind, sessionID string, data any) *opencode.Event {
	event := &opencode.Event{Type: kind, SessionID: sessionID}
	if data == nil {
		return event
	}
	encoded, err := json.Marshal(data)
	if err != nil {
		return nil
	}
	event.Data = encoded
	return event
}
