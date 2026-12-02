package dsh

import (
	"context"
	"encoding/json"
	"io"
	"testing"

	"github.com/insmtx/lework/backend/internal/agentd/opencode"
)

// followFrame 构造一帧 terminal/follow 的 item 值。
func followFrame(t *testing.T, frame map[string]any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(frame)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestCreateTerminalStoresAttachment(t *testing.T) {
	f := &fakeClient{terminalID: "t1", terminalStream: &fakeStream{}}
	b := NewBackend(f)
	term, err := b.CreateTerminal(context.Background(), "session-1", opencode.CreateTerminalRequest{
		Size: opencode.TerminalSize{Cols: 80, Rows: 24},
	})
	if err != nil || term.ID != "t1" {
		t.Fatalf("term = %+v, err = %v", term, err)
	}
	if term.Size != (opencode.TerminalSize{Cols: 80, Rows: 24}) {
		t.Fatalf("size = %+v", term.Size)
	}
	// terminal/create 在 0.2.x 不返回 controllerId；附件 id 由我们生成。
	if b.terminals["t1"].AttachmentID == "" {
		t.Fatalf("attachment = %+v", b.terminals["t1"])
	}
	if _, err := b.AttachTerminal(context.Background(), "session-1", "t1"); err != nil {
		t.Fatal(err)
	}
	if f.followedAttachment != b.terminals["t1"].AttachmentID {
		t.Fatalf("followed = %q, want %q", f.followedAttachment, b.terminals["t1"].AttachmentID)
	}
}

func TestCreateTerminalNormalizesSize(t *testing.T) {
	f := &fakeClient{terminalID: "t1", terminalStream: &fakeStream{}}
	b := NewBackend(f)
	term, err := b.CreateTerminal(context.Background(), "session-1", opencode.CreateTerminalRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if term.Size != (opencode.TerminalSize{Cols: 80, Rows: 24}) {
		t.Fatalf("size = %+v", term.Size)
	}
	if f.terminalCols != 80 || f.terminalRows != 24 {
		t.Fatalf("create cols/rows = %d/%d", f.terminalCols, f.terminalRows)
	}
}

func TestAttachTerminalReadsFrames(t *testing.T) {
	stream := &fakeStream{frames: []json.RawMessage{
		followFrame(t, map[string]any{"type": "snapshot", "sequence": 1, "screen": "hi", "info": map[string]any{"id": "t1"}}),
		followFrame(t, map[string]any{"type": "state", "info": map[string]any{"state": "running"}}),
		followFrame(t, map[string]any{"type": "output", "sequence": 2, "data": "there"}),
		followFrame(t, map[string]any{"type": "state", "info": map[string]any{"state": "exited"}}),
	}}
	f := &fakeClient{terminalID: "t1", terminalStream: stream}
	b := NewBackend(f)
	if _, err := b.CreateTerminal(context.Background(), "session-1", opencode.CreateTerminalRequest{}); err != nil {
		t.Fatal(err)
	}
	attachment, err := b.AttachTerminal(context.Background(), "session-1", "t1")
	if err != nil {
		t.Fatal(err)
	}

	for _, want := range []string{"hi", "there"} {
		_, data, err := attachment.Read(context.Background())
		if err != nil {
			t.Fatalf("read %q: %v", want, err)
		}
		if string(data) != want {
			t.Fatalf("read = %q, want %q", data, want)
		}
	}
	if _, _, err := attachment.Read(context.Background()); err != io.EOF {
		t.Fatalf("read after exit = %v, want io.EOF", err)
	}
}

func TestAttachTerminalWriteResize(t *testing.T) {
	f := &fakeClient{terminalID: "t1", terminalStream: &fakeStream{}}
	b := NewBackend(f)
	if _, err := b.CreateTerminal(context.Background(), "session-1", opencode.CreateTerminalRequest{}); err != nil {
		t.Fatal(err)
	}
	attachment, err := b.AttachTerminal(context.Background(), "session-1", "t1")
	if err != nil {
		t.Fatal(err)
	}
	wantAttachment := b.terminals["t1"].AttachmentID

	if err := attachment.WriteInput(context.Background(), []byte("ls\r")); err != nil {
		t.Fatal(err)
	}
	if f.writtenAttachment != wantAttachment || f.writtenData != "ls\r" {
		t.Fatalf("write = %q/%q, want %q/%q", f.writtenAttachment, f.writtenData, wantAttachment, "ls\r")
	}

	if err := attachment.Resize(context.Background(), opencode.TerminalSize{Cols: 120, Rows: 40}); err != nil {
		t.Fatal(err)
	}
	if f.resizedAttachment != wantAttachment || f.resizedCols != 120 || f.resizedRows != 40 {
		t.Fatalf("resize = %q/%d/%d", f.resizedAttachment, f.resizedCols, f.resizedRows)
	}
}

func TestCloseTerminalDeletesState(t *testing.T) {
	f := &fakeClient{terminalID: "t1", terminalStream: &fakeStream{}}
	b := NewBackend(f)
	if _, err := b.CreateTerminal(context.Background(), "session-1", opencode.CreateTerminalRequest{}); err != nil {
		t.Fatal(err)
	}
	if err := b.CloseTerminal(context.Background(), "session-1", "t1"); err != nil {
		t.Fatal(err)
	}
	if f.closedTerminal != "t1" {
		t.Fatalf("closed = %q, want t1", f.closedTerminal)
	}
	if _, err := b.AttachTerminal(context.Background(), "session-1", "t1"); err == nil {
		t.Fatal("attach after close should fail")
	}
}

func TestAttachmentCloseIdempotent(t *testing.T) {
	stream := &fakeStream{}
	f := &fakeClient{terminalID: "t1", terminalStream: stream}
	b := NewBackend(f)
	if _, err := b.CreateTerminal(context.Background(), "session-1", opencode.CreateTerminalRequest{}); err != nil {
		t.Fatal(err)
	}
	attachment, err := b.AttachTerminal(context.Background(), "session-1", "t1")
	if err != nil {
		t.Fatal(err)
	}
	if err := attachment.Close(); err != nil {
		t.Fatal(err)
	}
	if err := attachment.Close(); err != nil {
		t.Fatalf("second close: %v", err)
	}
	if !stream.isClosed() {
		t.Fatal("stream was not closed")
	}
}
