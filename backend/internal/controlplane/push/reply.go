package push

import (
	"bytes"
	"encoding/json"
	"strings"
)

// AssistantReply 从一条会话负载里取出最后一条助手回复。
//
// 只取最后一条：计划推送关心的是「这一轮最后回答了什么」，把整段历史
// 拼进去既不必要也会撑爆通知正文。兼容 {messages:[...]} 与裸数组两种
// 形态，解析失败返回空串而不是让推送链路 panic。
func AssistantReply(raw []byte) string {
	if len(raw) == 0 {
		return ""
	}

	var messages []replyMessage
	if bytes.HasPrefix(bytes.TrimSpace(raw), []byte("[")) {
		if err := json.Unmarshal(raw, &messages); err != nil {
			return ""
		}
	} else {
		var envelope struct {
			Messages []replyMessage `json:"messages"`
		}
		if err := json.Unmarshal(raw, &envelope); err != nil {
			return ""
		}
		messages = envelope.Messages
	}

	for i := len(messages) - 1; i >= 0; i-- {
		msg := messages[i]
		if msg.Role != "assistant" {
			continue
		}
		if text := strings.TrimSpace(msg.Text); text != "" {
			return collapseWhitespace(text)
		}
		return collapseWhitespace(replyPartsText(msg.Parts))
	}
	return ""
}

// replyMessage / replyPart 只声明推送用得到的字段，其余负载原样忽略。
type replyMessage struct {
	Role  string      `json:"role"`
	Text  string      `json:"text"`
	Parts []replyPart `json:"parts"`
}

type replyPart struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// replyPartsText 拼接正文片段。优先只取 type=="text" 的片段；某些旧负载
// 不带 type，只有在找不到任何带 type 的正文时才退回这些无类型片段。
func replyPartsText(parts []replyPart) string {
	var typed, untyped []string
	for _, part := range parts {
		if strings.TrimSpace(part.Text) == "" {
			continue
		}
		if part.Type == "text" {
			typed = append(typed, part.Text)
		} else if part.Type == "" {
			untyped = append(untyped, part.Text)
		}
	}
	if len(typed) > 0 {
		return strings.Join(typed, "")
	}
	return strings.Join(untyped, "")
}

// collapseWhitespace 把连续空白压成一个空格，并裁掉首尾空白。
func collapseWhitespace(text string) string {
	return strings.Join(strings.Fields(text), " ")
}
