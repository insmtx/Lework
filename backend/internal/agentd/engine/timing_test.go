package engine

import (
	"context"
	"encoding/json"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/insmtx/lework/backend/internal/agentd/opencode"
	"github.com/insmtx/lework/backend/pkg/messaging"
)

type timingTestSource struct {
	mu  sync.Mutex
	ch  chan opencode.Event
	err error
}

func newTimingTestSource() *timingTestSource {
	return &timingTestSource{ch: make(chan opencode.Event, 64)}
}

func (s *timingTestSource) SubscribeEvents(context.Context) (<-chan opencode.Event, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return nil, s.err
	}
	return s.ch, nil
}

func (s *timingTestSource) resetChannel() {
	s.mu.Lock()
	s.ch = make(chan opencode.Event, 64)
	s.mu.Unlock()
}

func (s *timingTestSource) send(t *testing.T, ev opencode.Event) {
	t.Helper()
	s.mu.Lock()
	ch := s.ch
	s.mu.Unlock()
	select {
	case ch <- ev:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out sending event to source")
	}
}

type timingTestHarness struct {
	t      *testing.T
	src    *timingTestSource
	norm   *TimingNormalizer
	out    <-chan opencode.Event
	cancel context.CancelFunc
	clock  int64
}

func newTimingTestHarness(t *testing.T, startMS int64) *timingTestHarness {
	t.Helper()
	src := newTimingTestSource()
	norm := NewTimingNormalizer(OpenCode, src)
	h := &timingTestHarness{t: t, src: src, norm: norm, clock: startMS}
	norm.now = func() time.Time {
		return time.UnixMilli(h.clock)
	}
	ctx, cancel := context.WithCancel(context.Background())
	h.cancel = cancel
	t.Cleanup(cancel)
	out, err := norm.SubscribeEvents(ctx)
	if err != nil {
		t.Fatalf("SubscribeEvents: %v", err)
	}
	h.out = out
	return h
}

func (h *timingTestHarness) setClock(ms int64) {
	h.clock = ms
}

func (h *timingTestHarness) send(ev opencode.Event) opencode.Event {
	h.t.Helper()
	h.src.send(h.t, ev)
	return readTimingTestEvent(h.t, h.out)
}

func readTimingTestEvent(t *testing.T, ch <-chan opencode.Event) opencode.Event {
	t.Helper()
	select {
	case ev, ok := <-ch:
		if !ok {
			t.Fatal("normalized event channel closed unexpectedly")
		}
		return ev
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for normalized event")
		return opencode.Event{}
	}
}

func timingTestEvent(eventType, sessionID string, fields map[string]any) opencode.Event {
	var data json.RawMessage
	if fields != nil {
		data, _ = json.Marshal(fields)
	}
	return opencode.Event{Type: eventType, SessionID: sessionID, Data: data}
}

func mustTiming(t *testing.T, ev opencode.Event) messaging.EventTiming {
	t.Helper()
	if ev.Timing == nil {
		t.Fatalf("%s: missing Timing", ev.Type)
	}
	return *ev.Timing
}

func TestTimingNormalizerPairsToolSpan(t *testing.T) {
	h := newTimingTestHarness(t, 1000)

	start := h.send(timingTestEvent("session.tool.called", "s1", map[string]any{"id": "c1", "name": "bash"}))
	startTiming := mustTiming(t, start)
	if startTiming.Kind != messaging.TimingKindTool || startTiming.ID != "c1" {
		t.Fatalf("start timing = %+v, want kind=tool id=c1", startTiming)
	}
	if startTiming.Category != "shell" {
		t.Fatalf("start category = %q, want shell", startTiming.Category)
	}
	if startTiming.Status != messaging.TimingStatusRunning {
		t.Fatalf("start status = %q, want running", startTiming.Status)
	}
	if startTiming.StartedAt != 1000 {
		t.Fatalf("start StartedAt = %d, want 1000", startTiming.StartedAt)
	}
	if startTiming.Source != messaging.TimingSourceDerived {
		t.Fatalf("start source = %q, want derived", startTiming.Source)
	}

	h.setClock(2500)
	end := h.send(timingTestEvent("session.tool.success", "s1", map[string]any{"id": "c1"}))
	endTiming := mustTiming(t, end)
	if endTiming.Status != messaging.TimingStatusCompleted {
		t.Fatalf("end status = %q, want completed", endTiming.Status)
	}
	if endTiming.DurationMS != 1500 {
		t.Fatalf("end DurationMS = %d, want 1500", endTiming.DurationMS)
	}
	if endTiming.StartedAt != 1000 || endTiming.CompletedAt != 2500 {
		t.Fatalf("end times = %d..%d, want 1000..2500", endTiming.StartedAt, endTiming.CompletedAt)
	}
	if endTiming.Category != "shell" {
		t.Fatalf("end category = %q, want shell preserved from start", endTiming.Category)
	}
}

func TestTimingNormalizerResolvesOpenCodeToolNameFromInputStarted(t *testing.T) {
	h := newTimingTestHarness(t, 1000)

	inputStarted := h.send(timingTestEvent("session.tool.input.started", "s1", map[string]any{
		"id": "c1", "name": "bash",
	}))
	if inputStarted.Timing != nil {
		t.Fatalf("input.started timing = %+v, want nil", inputStarted.Timing)
	}

	h.setClock(1100)
	called := mustTiming(t, h.send(timingTestEvent("session.tool.called", "s1", map[string]any{"id": "c1"})))
	if called.Category != "shell" || called.Status != messaging.TimingStatusRunning {
		t.Fatalf("called timing = %+v, want shell running", called)
	}
	if called.StartedAt != 1100 {
		t.Fatalf("called StartedAt = %d, want 1100", called.StartedAt)
	}

	h.setClock(1600)
	success := mustTiming(t, h.send(timingTestEvent("session.tool.success", "s1", map[string]any{"id": "c1"})))
	if success.Category != "shell" || success.Status != messaging.TimingStatusCompleted {
		t.Fatalf("success timing = %+v, want shell completed", success)
	}
	if success.DurationMS != 500 {
		t.Fatalf("success DurationMS = %d, want 500", success.DurationMS)
	}
}

func TestTimingNormalizerParallelToolsAndOrdinals(t *testing.T) {
	h := newTimingTestHarness(t, 100)

	h.setClock(100)
	c1Start := mustTiming(t, h.send(timingTestEvent("session.tool.called", "s1", map[string]any{"id": "c1", "name": "bash"})))
	h.setClock(200)
	c2Start := mustTiming(t, h.send(timingTestEvent("session.tool.called", "s1", map[string]any{"id": "c2", "name": "read"})))
	h.setClock(300)
	r0Start := mustTiming(t, h.send(timingTestEvent("session.reasoning.started", "s1", map[string]any{
		"assistantMessageID": "m1", "ordinal": 0,
	})))
	h.setClock(400)
	r1Start := mustTiming(t, h.send(timingTestEvent("session.reasoning.started", "s1", map[string]any{
		"assistantMessageID": "m1", "ordinal": 1,
	})))
	h.setClock(500)
	textStart := mustTiming(t, h.send(timingTestEvent("session.text.started", "s1", map[string]any{
		"assistantMessageID": "m1", "ordinal": 0,
	})))

	if c1Start.ID != "c1" || c2Start.ID != "c2" {
		t.Fatalf("tool IDs = %q/%q, want c1/c2", c1Start.ID, c2Start.ID)
	}
	if r0Start.ID != "m1:reasoning:0" || r1Start.ID != "m1:reasoning:1" {
		t.Fatalf("reasoning IDs = %q/%q, want m1:reasoning:0 / m1:reasoning:1", r0Start.ID, r1Start.ID)
	}
	if textStart.ID != "m1:text:0" {
		t.Fatalf("text ID = %q, want m1:text:0", textStart.ID)
	}
	if r0Start.ParentID != "m1" || r1Start.ParentID != "m1" || textStart.ParentID != "m1" {
		t.Fatalf("part parent IDs = %q/%q/%q, want m1", r0Start.ParentID, r1Start.ParentID, textStart.ParentID)
	}

	h.setClock(600)
	c2End := mustTiming(t, h.send(timingTestEvent("session.tool.success", "s1", map[string]any{"id": "c2"})))
	h.setClock(700)
	c1End := mustTiming(t, h.send(timingTestEvent("session.tool.success", "s1", map[string]any{"id": "c1"})))
	h.setClock(800)
	r1End := mustTiming(t, h.send(timingTestEvent("session.reasoning.ended", "s1", map[string]any{
		"assistantMessageID": "m1", "ordinal": 1,
	})))
	h.setClock(900)
	r0End := mustTiming(t, h.send(timingTestEvent("session.reasoning.ended", "s1", map[string]any{
		"assistantMessageID": "m1", "ordinal": 0,
	})))
	h.setClock(1000)
	textEnd := mustTiming(t, h.send(timingTestEvent("session.text.ended", "s1", map[string]any{
		"assistantMessageID": "m1", "ordinal": 0,
	})))

	cases := []struct {
		name string
		got  messaging.EventTiming
		id   string
		dur  int64
	}{
		{"c2", c2End, "c2", 400},
		{"c1", c1End, "c1", 600},
		{"reasoning:1", r1End, "m1:reasoning:1", 400},
		{"reasoning:0", r0End, "m1:reasoning:0", 600},
		{"text:0", textEnd, "m1:text:0", 500},
	}
	for _, tc := range cases {
		if tc.got.ID != tc.id {
			t.Errorf("%s ID = %q, want %q", tc.name, tc.got.ID, tc.id)
		}
		if tc.got.DurationMS != tc.dur {
			t.Errorf("%s DurationMS = %d, want %d", tc.name, tc.got.DurationMS, tc.dur)
		}
		if tc.got.Status != messaging.TimingStatusCompleted {
			t.Errorf("%s status = %q, want completed", tc.name, tc.got.Status)
		}
	}
}

func TestTimingNormalizerProgressDoesNotMoveStart(t *testing.T) {
	h := newTimingTestHarness(t, 100)

	start := mustTiming(t, h.send(timingTestEvent("session.tool.called", "s1", map[string]any{"id": "c1", "name": "bash"})))
	if start.StartedAt != 100 {
		t.Fatalf("start StartedAt = %d, want 100", start.StartedAt)
	}

	h.setClock(500)
	progress := mustTiming(t, h.send(timingTestEvent("session.tool.progress", "s1", map[string]any{"id": "c1"})))
	if progress.StartedAt != 100 {
		t.Fatalf("progress StartedAt = %d, want 100", progress.StartedAt)
	}
	if progress.Status != messaging.TimingStatusRunning {
		t.Fatalf("progress status = %q, want running", progress.Status)
	}

	h.setClock(900)
	end := mustTiming(t, h.send(timingTestEvent("session.tool.success", "s1", map[string]any{"id": "c1"})))
	if end.StartedAt != 100 {
		t.Fatalf("end StartedAt = %d, want 100", end.StartedAt)
	}
	if end.CompletedAt != 900 {
		t.Fatalf("end CompletedAt = %d, want 900", end.CompletedAt)
	}
	if end.DurationMS != 800 {
		t.Fatalf("end DurationMS = %d, want 800", end.DurationMS)
	}
}

func TestTimingNormalizerDeltaStartsTextAndReasoning(t *testing.T) {
	h := newTimingTestHarness(t, 1000)

	textStart := mustTiming(t, h.send(timingTestEvent("session.text.delta", "s1", map[string]any{
		"assistantMessageID": "m1", "ordinal": 0, "delta": "hi",
	})))
	if textStart.Kind != messaging.TimingKindText || textStart.ID != "m1:text:0" {
		t.Fatalf("text delta timing = %+v, want kind=text id=m1:text:0", textStart)
	}
	if textStart.StartedAt != 1000 || textStart.Source != messaging.TimingSourceDerived {
		t.Fatalf("text delta start = %d source=%q, want 1000 derived", textStart.StartedAt, textStart.Source)
	}
	if textStart.Status != messaging.TimingStatusRunning || textStart.ParentID != "m1" {
		t.Fatalf("text delta timing = %+v, want running with parent m1", textStart)
	}

	h.setClock(1300)
	textProgress := mustTiming(t, h.send(timingTestEvent("session.text.delta", "s1", map[string]any{
		"assistantMessageID": "m1", "ordinal": 0, "delta": "!",
	})))
	if textProgress.StartedAt != 1000 {
		t.Fatalf("second text delta StartedAt = %d, want 1000", textProgress.StartedAt)
	}

	h.setClock(1500)
	textEnd := mustTiming(t, h.send(timingTestEvent("session.text.ended", "s1", map[string]any{
		"assistantMessageID": "m1", "ordinal": 0,
	})))
	if textEnd.Status != messaging.TimingStatusCompleted || textEnd.DurationMS != 500 {
		t.Fatalf("text end = %+v, want completed duration 500", textEnd)
	}

	h.setClock(2000)
	reasonStart := mustTiming(t, h.send(timingTestEvent("session.reasoning.delta", "s1", map[string]any{
		"assistantMessageID": "m1", "ordinal": 1, "delta": "thinking",
	})))
	if reasonStart.Kind != messaging.TimingKindReasoning || reasonStart.ID != "m1:reasoning:1" {
		t.Fatalf("reasoning delta timing = %+v, want kind=reasoning id=m1:reasoning:1", reasonStart)
	}
	if reasonStart.StartedAt != 2000 || reasonStart.Status != messaging.TimingStatusRunning {
		t.Fatalf("reasoning delta timing = %+v, want started 2000 running", reasonStart)
	}

	h.setClock(2600)
	reasonEnd := mustTiming(t, h.send(timingTestEvent("session.reasoning.ended", "s1", map[string]any{
		"assistantMessageID": "m1", "ordinal": 1,
	})))
	if reasonEnd.Status != messaging.TimingStatusCompleted || reasonEnd.DurationMS != 600 {
		t.Fatalf("reasoning end = %+v, want completed duration 600", reasonEnd)
	}

	h.setClock(3000)
	if got := h.send(timingTestEvent("session.text.delta", "s1", map[string]any{"ordinal": 0, "delta": "x"})); got.Timing != nil {
		t.Fatalf("text delta without assistantMessageID timing = %+v, want nil", got.Timing)
	}
	if got := h.send(timingTestEvent("session.reasoning.delta", "s1", map[string]any{"ordinal": 0, "delta": "x"})); got.Timing != nil {
		t.Fatalf("reasoning delta without assistantMessageID timing = %+v, want nil", got.Timing)
	}
}

func TestTimingNormalizerExecutionTerminalClosesChildren(t *testing.T) {
	h := newTimingTestHarness(t, 100)

	execStart := mustTiming(t, h.send(timingTestEvent("session.execution.started", "s1", map[string]any{"sessionID": "s1"})))
	if execStart.Kind != messaging.TimingKindExecution || execStart.ID != "s1" {
		t.Fatalf("execution start timing = %+v, want kind=execution id=s1", execStart)
	}
	if execStart.Status != messaging.TimingStatusRunning || execStart.StartedAt != 100 {
		t.Fatalf("execution start timing = %+v, want running at 100", execStart)
	}

	h.setClock(200)
	_ = h.send(timingTestEvent("session.tool.called", "s1", map[string]any{"id": "c1", "name": "bash"}))
	h.setClock(300)
	_ = h.send(timingTestEvent("session.reasoning.started", "s1", map[string]any{
		"assistantMessageID": "m1", "ordinal": 0,
	}))

	h.setClock(400)
	execFailed := mustTiming(t, h.send(timingTestEvent("session.execution.failed", "s1", map[string]any{"sessionID": "s1"})))
	if execFailed.Kind != messaging.TimingKindExecution || execFailed.ID != "s1" {
		t.Fatalf("execution failed timing = %+v, want kind=execution id=s1", execFailed)
	}
	if execFailed.Status != messaging.TimingStatusFailed {
		t.Fatalf("execution failed status = %q, want failed", execFailed.Status)
	}
	if execFailed.StartedAt != 100 || execFailed.CompletedAt != 400 || execFailed.DurationMS != 300 {
		t.Fatalf("execution failed timing = %+v, want 100..400 duration 300", execFailed)
	}

	interrupted := make(map[string]messaging.EventTiming)
	for range 2 {
		ev := readTimingTestEvent(t, h.out)
		if ev.Type != timingInterruptedEventType || ev.SessionID != "s1" {
			t.Fatalf("interrupted child event = %+v", ev)
		}
		timing := mustTiming(t, ev)
		if timing.Status != messaging.TimingStatusInterrupted {
			t.Fatalf("interrupted child status = %q, want interrupted", timing.Status)
		}
		if timing.CompletedAt != 0 || timing.DurationMS != 0 {
			t.Fatalf("interrupted child fabricated completion: %+v", timing)
		}
		interrupted[timing.ID] = timing
	}
	toolInterrupted, ok := interrupted["c1"]
	if !ok || toolInterrupted.Kind != messaging.TimingKindTool ||
		toolInterrupted.StartedAt != 200 || toolInterrupted.Category != "shell" ||
		toolInterrupted.Source != messaging.TimingSourceDerived {
		t.Fatalf("interrupted tool timing = %+v, ok=%v", toolInterrupted, ok)
	}
	reasoningInterrupted, ok := interrupted["m1:reasoning:0"]
	if !ok || reasoningInterrupted.Kind != messaging.TimingKindReasoning ||
		reasoningInterrupted.ParentID != "m1" || reasoningInterrupted.StartedAt != 300 ||
		reasoningInterrupted.Source != messaging.TimingSourceDerived {
		t.Fatalf("interrupted reasoning timing = %+v, ok=%v", reasoningInterrupted, ok)
	}

	h.setClock(1000)
	toolAfter := mustTiming(t, h.send(timingTestEvent("session.tool.success", "s1", map[string]any{"id": "c1"})))
	if toolAfter.StartedAt != 0 || toolAfter.DurationMS != 0 {
		t.Fatalf("tool after terminal reused stale start: %+v", toolAfter)
	}
	h.setClock(1100)
	reasonAfter := mustTiming(t, h.send(timingTestEvent("session.reasoning.ended", "s1", map[string]any{
		"assistantMessageID": "m1", "ordinal": 0,
	})))
	if reasonAfter.StartedAt != 0 || reasonAfter.DurationMS != 0 {
		t.Fatalf("reasoning after terminal reused stale start: %+v", reasonAfter)
	}

	h.setClock(2000)
	noStartFailed := mustTiming(t, h.send(timingTestEvent("session.execution.failed", "s2", map[string]any{"sessionID": "s2"})))
	if noStartFailed.Status != messaging.TimingStatusFailed {
		t.Fatalf("terminal without start status = %q, want failed", noStartFailed.Status)
	}
	if noStartFailed.StartedAt != 0 || noStartFailed.DurationMS != 0 {
		t.Fatalf("terminal without start fabricated timing: %+v", noStartFailed)
	}
}

func TestTimingNormalizerClockSkewClearsDuration(t *testing.T) {
	h := newTimingTestHarness(t, 5000)
	_ = h.send(timingTestEvent("session.tool.called", "s1", map[string]any{"id": "c1", "name": "bash"}))

	h.setClock(1000)
	end := mustTiming(t, h.send(timingTestEvent("session.tool.success", "s1", map[string]any{"id": "c1"})))
	if end.DurationMS != 0 {
		t.Fatalf("skew DurationMS = %d, want 0", end.DurationMS)
	}
	if end.StartedAt != 5000 || end.CompletedAt != 1000 {
		t.Fatalf("skew times = %d..%d, want 5000..1000 preserved", end.StartedAt, end.CompletedAt)
	}
}

func TestTimingNormalizerPreservesEngineHintAndDurationOnly(t *testing.T) {
	h := newTimingTestHarness(t, 9999)

	engineEvent := timingTestEvent("session.tool.success", "s1", map[string]any{"id": "c1"})
	engineEvent.Timing = &messaging.EventTiming{
		StartedAt:   1234,
		CompletedAt: 5678,
		Source:      messaging.TimingSourceEngine,
	}
	engineTiming := mustTiming(t, h.send(engineEvent))
	if engineTiming.Kind != messaging.TimingKindTool || engineTiming.ID != "c1" {
		t.Fatalf("engine hint timing = %+v, want kind=tool id=c1", engineTiming)
	}
	if engineTiming.Source != messaging.TimingSourceEngine {
		t.Fatalf("engine hint source = %q, want engine", engineTiming.Source)
	}
	if engineTiming.StartedAt != 1234 || engineTiming.CompletedAt != 5678 {
		t.Fatalf("engine hint times = %d..%d, want 1234..5678", engineTiming.StartedAt, engineTiming.CompletedAt)
	}
	if engineTiming.DurationMS != 4444 {
		t.Fatalf("engine hint DurationMS = %d, want 4444", engineTiming.DurationMS)
	}
	if engineTiming.Status != messaging.TimingStatusCompleted {
		t.Fatalf("engine hint status = %q, want completed", engineTiming.Status)
	}

	durationEvent := timingTestEvent("session.tool.success", "s1", map[string]any{"id": "c2"})
	durationEvent.Timing = &messaging.EventTiming{
		DurationMS: 1500,
		Source:     messaging.TimingSourceEngine,
	}
	durationTiming := mustTiming(t, h.send(durationEvent))
	if durationTiming.Source != messaging.TimingSourceEngine {
		t.Fatalf("duration-only source = %q, want engine", durationTiming.Source)
	}
	if durationTiming.DurationMS != 1500 {
		t.Fatalf("duration-only DurationMS = %d, want 1500", durationTiming.DurationMS)
	}
	if durationTiming.StartedAt != 0 || durationTiming.CompletedAt != 0 {
		t.Fatalf("duration-only times = %d..%d, want omitted", durationTiming.StartedAt, durationTiming.CompletedAt)
	}
	if durationTiming.Kind != messaging.TimingKindTool || durationTiming.ID != "c2" {
		t.Fatalf("duration-only timing = %+v, want kind=tool id=c2", durationTiming)
	}
}

func TestTimingNormalizerStepMapsToTurn(t *testing.T) {
	h := newTimingTestHarness(t, 5000)

	stepStart := mustTiming(t, h.send(timingTestEvent("session.step.started", "s1", map[string]any{
		"assistantMessageID": "m1", "started": 1000,
	})))
	if stepStart.Kind != messaging.TimingKindTurn || stepStart.ID != "m1" {
		t.Fatalf("step start timing = %+v, want kind=turn id=m1", stepStart)
	}
	if stepStart.StartedAt != 1000 {
		t.Fatalf("step start StartedAt = %d, want 1000", stepStart.StartedAt)
	}
	if stepStart.Status != messaging.TimingStatusRunning {
		t.Fatalf("step start status = %q, want running", stepStart.Status)
	}

	h.setClock(2500)
	stepEnd := mustTiming(t, h.send(timingTestEvent("session.step.ended", "s1", map[string]any{
		"assistantMessageID": "m1",
	})))
	if stepEnd.Kind != messaging.TimingKindTurn || stepEnd.ID != "m1" {
		t.Fatalf("step end timing = %+v, want kind=turn id=m1", stepEnd)
	}
	if stepEnd.Status != messaging.TimingStatusCompleted || stepEnd.DurationMS != 1500 {
		t.Fatalf("step end timing = %+v, want completed duration 1500", stepEnd)
	}

	if got := h.send(timingTestEvent("session.step.started", "s1", map[string]any{"started": 1000})); got.Timing != nil {
		t.Fatalf("step started without assistantMessageID timing = %+v, want nil", got.Timing)
	}
	if got := h.send(timingTestEvent("session.step.ended", "s1", map[string]any{})); got.Timing != nil {
		t.Fatalf("step ended without assistantMessageID timing = %+v, want nil", got.Timing)
	}
}

func TestTimingNormalizerResubscribeClearsOpenSpans(t *testing.T) {
	src := newTimingTestSource()
	norm := NewTimingNormalizer(OpenCode, src)
	clock := int64(100)
	norm.now = func() time.Time { return time.UnixMilli(clock) }

	ctx1, cancel1 := context.WithCancel(context.Background())
	out1, err := norm.SubscribeEvents(ctx1)
	if err != nil {
		t.Fatalf("first SubscribeEvents: %v", err)
	}
	src.send(t, timingTestEvent("session.tool.called", "s1", map[string]any{"id": "c1", "name": "bash"}))
	start := mustTiming(t, readTimingTestEvent(t, out1))
	if start.StartedAt != 100 {
		t.Fatalf("start StartedAt = %d, want 100", start.StartedAt)
	}
	cancel1()
	select {
	case _, ok := <-out1:
		if ok {
			t.Fatal("first subscription channel delivered extra event after cancel")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("first subscription channel did not close after cancel")
	}

	src.resetChannel()
	clock = 500
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	out2, err := norm.SubscribeEvents(ctx2)
	if err != nil {
		t.Fatalf("second SubscribeEvents: %v", err)
	}
	src.send(t, timingTestEvent("session.tool.success", "s1", map[string]any{"id": "c1"}))
	end := mustTiming(t, readTimingTestEvent(t, out2))
	if end.StartedAt != 0 || end.DurationMS != 0 {
		t.Fatalf("resubscribed end reused stale span: %+v", end)
	}
	if end.CompletedAt != 500 || end.Status != messaging.TimingStatusCompleted {
		t.Fatalf("resubscribed end timing = %+v, want completed at 500", end)
	}
}

func TestTimingNormalizerPassesThroughUnknownEvent(t *testing.T) {
	h := newTimingTestHarness(t, 1000)
	in := opencode.Event{
		ID:        "evt_1",
		Type:      "session.updated",
		SessionID: "s1",
		Data:      json.RawMessage(`{"sessionID":"s1","title":"renamed"}`),
	}
	got := h.send(in)
	if !reflect.DeepEqual(got, in) {
		t.Fatalf("unknown event = %+v, want unchanged %+v", got, in)
	}
	if got.Timing != nil {
		t.Fatalf("unknown event timing = %+v, want nil", got.Timing)
	}
}

func TestTimingNormalizerCleansExpiredSpans(t *testing.T) {
	h := newTimingTestHarness(t, 1000)
	_ = h.send(timingTestEvent("session.tool.called", "s1", map[string]any{"id": "c1", "name": "bash"}))

	h.setClock(1000 + timingSpanWindow.Milliseconds() + 1)
	end := mustTiming(t, h.send(timingTestEvent("session.tool.success", "s1", map[string]any{"id": "c1"})))
	if end.StartedAt != 0 || end.DurationMS != 0 {
		t.Fatalf("expired span was reused: %+v", end)
	}
}

func TestTimingNormalizerStaleSubscriptionCannotWriteSpans(t *testing.T) {
	src := newTimingTestSource()
	norm := NewTimingNormalizer(OpenCode, src)

	clock := int64(100)
	entered := make(chan struct{})
	release := make(chan struct{})
	var blockOnce sync.Once
	norm.now = func() time.Time {
		now := time.UnixMilli(clock)
		blockOnce.Do(func() {
			close(entered)
			<-release
		})
		return now
	}

	ctx1, cancel1 := context.WithCancel(context.Background())
	out1, err := norm.SubscribeEvents(ctx1)
	if err != nil {
		t.Fatalf("first SubscribeEvents: %v", err)
	}
	src.send(t, timingTestEvent("session.tool.called", "s1", map[string]any{"id": "c1", "name": "bash"}))
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("old subscription never entered normalize")
	}

	cancel1()
	src.resetChannel()
	clock = 500
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	out2, err := norm.SubscribeEvents(ctx2)
	if err != nil {
		t.Fatalf("second SubscribeEvents: %v", err)
	}

	// Let the stale event resume only after the new generation owns open spans.
	close(release)
	for closed := false; !closed; {
		select {
		case _, ok := <-out1:
			closed = !ok
		case <-time.After(2 * time.Second):
			t.Fatal("old subscription did not exit")
		}
	}

	src.send(t, timingTestEvent("session.tool.success", "s1", map[string]any{"id": "c1"}))
	end := mustTiming(t, readTimingTestEvent(t, out2))
	if end.StartedAt != 0 || end.DurationMS != 0 {
		t.Fatalf("stale event wrote open span into new subscription: %+v", end)
	}
	if end.CompletedAt != 500 || end.Status != messaging.TimingStatusCompleted {
		t.Fatalf("new subscription end timing = %+v, want completed at 500", end)
	}
}

func TestTimingNormalizerDropsUnitMismatchedDuration(t *testing.T) {
	h := newTimingTestHarness(t, 9999)
	event := timingTestEvent("session.tool.success", "s1", map[string]any{"id": "c1"})
	const (
		startedAt   = int64(1_700_000_000)
		completedAt = int64(1_700_050_000_000)
	)
	event.Timing = &messaging.EventTiming{
		StartedAt:   startedAt,
		CompletedAt: completedAt,
		Source:      messaging.TimingSourceEngine,
	}
	timing := mustTiming(t, h.send(event))
	if timing.DurationMS != 0 {
		t.Fatalf("unit mismatch DurationMS = %d, want 0", timing.DurationMS)
	}
	if timing.StartedAt != startedAt || timing.CompletedAt != completedAt {
		t.Fatalf("unit mismatch times = %d..%d, want %d..%d preserved", timing.StartedAt, timing.CompletedAt, startedAt, completedAt)
	}
	if timing.Source != messaging.TimingSourceEngine {
		t.Fatalf("unit mismatch source = %q, want engine", timing.Source)
	}
}

func TestTimingNormalizerDropsConflictingExplicitDuration(t *testing.T) {
	cases := []struct {
		name        string
		startedAt   int64
		completedAt int64
		explicitMS  int64
	}{
		{"explicit much larger", 1000, 2000, 500_000},
		{"computed much larger", 100_000, 200_000, 500},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newTimingTestHarness(t, 9999)
			event := timingTestEvent("session.tool.success", "s1", map[string]any{"id": "c1"})
			event.Timing = &messaging.EventTiming{
				StartedAt:   tc.startedAt,
				CompletedAt: tc.completedAt,
				DurationMS:  tc.explicitMS,
				Source:      messaging.TimingSourceEngine,
			}
			timing := mustTiming(t, h.send(event))
			if timing.DurationMS != 0 {
				t.Fatalf("conflicting duration = %d, want 0", timing.DurationMS)
			}
			if timing.StartedAt != tc.startedAt || timing.CompletedAt != tc.completedAt {
				t.Fatalf("conflicting times = %d..%d, want %d..%d preserved",
					timing.StartedAt, timing.CompletedAt, tc.startedAt, tc.completedAt)
			}
			if timing.Source != messaging.TimingSourceEngine {
				t.Fatalf("conflicting source = %q, want engine", timing.Source)
			}
		})
	}
}
