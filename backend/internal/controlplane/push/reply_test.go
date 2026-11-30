package push

import "testing"

func TestAssistantReplyTakesLastAssistantText(t *testing.T) {
	raw := []byte(`{"messages":[
		{"role":"assistant","parts":[{"type":"text","text":"旧回复"}]},
		{"role":"user","text":"今天交了吗"},
		{"role":"assistant","parts":[{"type":"text","text":"还没提交，记得补。"},{"type":"tool"}]}
	]}`)
	if got := AssistantReply(raw); got != "还没提交，记得补。" {
		t.Fatalf("reply = %q", got)
	}
}

func TestAssistantReplyAcceptsBareArrayAndCollapsesWhitespace(t *testing.T) {
	raw := []byte(`[
		{"role":"user","text":"在吗"},
		{"role":"assistant","text":"  今天\n\n 没有 交  "}
	]`)
	if got := AssistantReply(raw); got != "今天 没有 交" {
		t.Fatalf("reply = %q", got)
	}
}

func TestAssistantReplyPrefersTextThenParts(t *testing.T) {
	raw := []byte(`{"messages":[
		{"role":"assistant","parts":[{"type":"text","text":"第一段"},{"type":"text","text":"第二段"}]}
	]}`)
	if got := AssistantReply(raw); got != "第一段第二段" {
		t.Fatalf("reply = %q", got)
	}
}

// TestAssistantReplyTextWinsOverParts 覆盖 AgentD 的真实形态：同一条助手
// 消息同时带 text 与 parts，text 才是最终正文。
func TestAssistantReplyTextWinsOverParts(t *testing.T) {
	raw := []byte(`{"messages":[
		{"role":"assistant","text":"最终回答","parts":[{"type":"text","text":"过程片段"}]}
	]}`)
	if got := AssistantReply(raw); got != "最终回答" {
		t.Fatalf("reply = %q, want the message text to win", got)
	}
}

func TestAssistantReplyIgnoresMalformedInput(t *testing.T) {
	for _, raw := range [][]byte{
		nil,
		[]byte("not-json"),
		[]byte(`{"messages":"nope"}`),
		[]byte(`{"messages":[{"role":"assistant","parts":42}]}`),
	} {
		if got := AssistantReply(raw); got != "" {
			t.Fatalf("reply = %q for %s, want empty", got, raw)
		}
	}
}
