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
