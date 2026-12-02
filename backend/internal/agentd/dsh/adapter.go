package dsh

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/insmtx/lework/backend/internal/agentd/opencode"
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
	Data json.RawMessage `json:"data"`
}

// messageEventData 兼容两种消息载荷：assistant/message 把消息包在 message 里，
// 真实 DSH 的 user/message 直接把消息放在 data 上。
type messageEventData struct {
	Turn    int            `json:"turn"`
	Step    int            `json:"step"`
	Message messageBody    `json:"message"`
	ID      string         `json:"id"`
	Content []contentBlock `json:"content"`
}

type messageBody struct {
	ID      string         `json:"id"`
	Content []contentBlock `json:"content"`
}

// body 返回实际消息体；有 wrapped 的 message 时以它为准。
func (d messageEventData) body() messageBody {
	if d.Message.ID != "" || len(d.Message.Content) > 0 {
		return d.Message
	}
	return messageBody{ID: d.ID, Content: d.Content}
}

// contentBlock 只取渲染需要的文本块，其余类型（reasoning、image 等）忽略。
type contentBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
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
	results := make(map[string]toolResultData)
	lastAssistant := -1

	for _, raw := range records {
		var rec pageRecord
		if err := json.Unmarshal(raw, &rec); err != nil {
			return opencode.MessagePage{}, fmt.Errorf("decode dsh session/page record: %w", err)
		}
		if rec.Type != "event" {
			continue
		}
		switch rec.Event.Type {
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
				message.Parts = textParts(body.Content)
				lastAssistant = len(messages)
				assistantIndex[turnStep{turn: data.Turn, step: data.Step}] = lastAssistant
			}
			messages = append(messages, message)

		case "tool/call":
			var call toolCallData
			if err := json.Unmarshal(rec.Event.Data, &call); err != nil {
				return opencode.MessagePage{}, fmt.Errorf("decode dsh tool/call data: %w", err)
			}
			calls = append(calls, pendingCall{toolCallData: call, fallback: lastAssistant})

		case "tool/result":
			var result toolResultData
			if err := json.Unmarshal(rec.Event.Data, &result); err != nil {
				return opencode.MessagePage{}, fmt.Errorf("decode dsh tool/result data: %w", err)
			}
			results[result.callID()] = result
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
		if result, ok := results[call.CallID]; ok {
			state.Output = joinText(result.Message.Content)
			state.Error = errorText(result.Error)
			if hasToolError(result.Error) || result.Message.IsError {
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
		messages[index].Parts = append(messages[index].Parts, part)
	}

	// paginate 从游标向前取页（events[cut:end]），因此截掉头部保留最新一段，
	// 输出保持输入已有的升序。
	if limit > 0 && len(messages) > limit {
		messages = messages[len(messages)-limit:]
	}
	return opencode.MessagePage{Messages: messages}, nil
}

// textParts 保留文本块顺序，工具 part 随后由调用方追加。
func textParts(blocks []contentBlock) []opencode.ContentPart {
	parts := make([]opencode.ContentPart, 0, len(blocks))
	for _, block := range blocks {
		if block.Type == "text" && block.Text != "" {
			parts = append(parts, opencode.ContentPart{Type: "text", Text: block.Text})
		}
	}
	return parts
}

// joinText 拼接内容里的 text 块。
func joinText(blocks []contentBlock) string {
	var b strings.Builder
	for _, block := range blocks {
		if block.Type == "text" {
			b.WriteString(block.Text)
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
	}
}
