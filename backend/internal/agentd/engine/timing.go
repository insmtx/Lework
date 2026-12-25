package engine

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/ygpkg/yg-go/logs"

	"github.com/insmtx/lework/backend/internal/agentd/opencode"
	"github.com/insmtx/lework/backend/pkg/messaging"
)

// timingSpanWindow bounds how long an unclosed derived span may live so a lost
// terminal event cannot leak memory across a long-lived agent process.
const timingSpanWindow = 30 * time.Minute

// timingInterruptedEventType carries synthetic interrupted timings for child
// spans left open when an execution reaches a terminal state.
const timingInterruptedEventType = "session.timing.interrupted"

// TimingNormalizer pairs engine start/progress/end events into EventTiming
// spans. It wraps a single EventSource so span keys stay isolated per engine and
// parallel tools or part ordinals never overwrite each other.
type TimingNormalizer struct {
	engine string
	source EventSource
	now    func() time.Time

	mu         sync.Mutex
	open       map[timingSpanKey]timingSpan
	toolNames  map[timingSpanKey]cachedToolName
	generation uint64
}

type timingSpanKey struct {
	engine    string
	sessionID string
	kind      messaging.TimingKind
	id        string
}

type cachedToolName struct {
	name   string
	seenAt time.Time
}

type timingSpan struct {
	startedAt int64
	openedAt  time.Time
	source    messaging.TimingSource
	parentID  string
	category  string
}

type timingPhase int

const (
	timingPhaseStart timingPhase = iota
	timingPhaseProgress
	timingPhaseEnd
)

type timingEventPayload struct {
	ID                 string `json:"id"`
	Name               string `json:"name"`
	ToolName           string `json:"toolName"`
	Tool               string `json:"tool"`
	AssistantMessageID string `json:"assistantMessageID"`
	Ordinal            int    `json:"ordinal"`
	SessionID          string `json:"sessionID"`
	Started            int64  `json:"started"`
}

// NewTimingNormalizer wraps source with a span tracker for one engine. The
// engine name is part of every key so merged streams from different engines
// cannot collide on session/tool IDs.
func NewTimingNormalizer(engineName string, source EventSource) *TimingNormalizer {
	return &TimingNormalizer{
		engine:    engineName,
		source:    source,
		now:       time.Now,
		open:      make(map[timingSpanKey]timingSpan),
		toolNames: make(map[timingSpanKey]cachedToolName),
	}
}

// SubscribeEvents resets open spans at subscription start and teardown because
// reconnect history is authoritative from snapshots, not stale local state.
func (n *TimingNormalizer) SubscribeEvents(ctx context.Context) (<-chan opencode.Event, error) {
	ch, err := n.source.SubscribeEvents(ctx)
	if err != nil {
		return nil, err
	}
	if ch == nil {
		return nil, errors.New("engine: timing normalizer received nil event channel")
	}

	generation := n.resetSpans()
	out := make(chan opencode.Event)
	go func() {
		defer close(out)
		defer n.clearSpans(generation)
		for {
			select {
			case <-ctx.Done():
				return
			case ev, ok := <-ch:
				if !ok {
					return
				}
				for _, normalized := range n.normalize(ev, generation) {
					select {
					case out <- normalized:
					case <-ctx.Done():
						return
					}
				}
			}
		}
	}()
	return out, nil
}

func (n *TimingNormalizer) resetSpans() uint64 {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.generation++
	n.open = make(map[timingSpanKey]timingSpan)
	n.toolNames = make(map[timingSpanKey]cachedToolName)
	return n.generation
}

func (n *TimingNormalizer) clearSpans(generation uint64) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.generation == generation {
		n.open = make(map[timingSpanKey]timingSpan)
		n.toolNames = make(map[timingSpanKey]cachedToolName)
	}
}

func (n *TimingNormalizer) pruneLocked(now time.Time) {
	for key, span := range n.open {
		if now.Sub(span.openedAt) > timingSpanWindow {
			delete(n.open, key)
		}
	}
	for key, cached := range n.toolNames {
		if now.Sub(cached.seenAt) > timingSpanWindow {
			delete(n.toolNames, key)
		}
	}
}

func (n *TimingNormalizer) recordToolName(
	ev opencode.Event,
	payload timingEventPayload,
	nowTime time.Time,
	generation uint64,
) {
	sessionID := ev.SessionID
	if sessionID == "" {
		sessionID = payload.SessionID
	}
	key := timingSpanKey{
		engine:    n.engine,
		sessionID: sessionID,
		kind:      messaging.TimingKindTool,
		id:        payload.ID,
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.generation != generation {
		return
	}
	if n.toolNames == nil {
		n.toolNames = make(map[timingSpanKey]cachedToolName)
	}
	n.pruneLocked(nowTime)
	n.toolNames[key] = cachedToolName{name: timingToolName(payload), seenAt: nowTime}
}

func (n *TimingNormalizer) interruptSessionLocked(sessionID string) []opencode.Event {
	keys := make([]timingSpanKey, 0)
	for key := range n.open {
		if key.engine == n.engine && key.sessionID == sessionID {
			keys = append(keys, key)
		}
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].kind != keys[j].kind {
			return keys[i].kind < keys[j].kind
		}
		return keys[i].id < keys[j].id
	})
	events := make([]opencode.Event, 0, len(keys))
	for _, key := range keys {
		span := n.open[key]
		delete(n.open, key)
		timing := messaging.NormalizeTiming(messaging.EventTiming{
			Kind:      key.kind,
			ID:        key.id,
			ParentID:  span.parentID,
			Category:  span.category,
			StartedAt: span.startedAt,
			Status:    messaging.TimingStatusInterrupted,
			Source:    span.source,
		})
		events = append(events, opencode.Event{
			Type:      timingInterruptedEventType,
			SessionID: sessionID,
			Timing:    &timing,
		})
	}
	return events
}

func (n *TimingNormalizer) currentTime() time.Time {
	if n.now != nil {
		return n.now()
	}
	return time.Now()
}

func (n *TimingNormalizer) normalize(ev opencode.Event, generation uint64) []opencode.Event {
	kind, phase, status, ok := classifyTimingEvent(ev.Type)
	isToolEvent := strings.HasPrefix(ev.Type, "session.tool.")
	var payload timingEventPayload
	if len(ev.Data) > 0 && (ok || isToolEvent) {
		_ = json.Unmarshal(ev.Data, &payload)
	}
	var nowTime time.Time
	nowReady := false
	if isToolEvent && payload.ID != "" && timingToolName(payload) != "" {
		nowTime = n.currentTime()
		nowReady = true
		n.recordToolName(ev, payload, nowTime, generation)
	}
	if !ok {
		return []opencode.Event{ev}
	}

	timing, sessionID, ok := timingSkeleton(ev, kind, payload, ev.Timing)
	if !ok {
		return []opencode.Event{ev}
	}

	var hint messaging.EventTiming
	hasHint := false
	if ev.Timing != nil {
		hint = *ev.Timing
		hasHint = true
	}
	// session.step.started may carry the engine's start timestamp directly.
	if payload.Started > 0 && hint.StartedAt == 0 {
		hint.StartedAt = payload.Started
		if hint.Source == "" {
			hint.Source = messaging.TimingSourceEngine
		}
		hasHint = true
	}
	if hasHint {
		if timing.ParentID == "" && hint.ParentID != "" {
			timing.ParentID = hint.ParentID
		}
		if timing.Category == "" && hint.Category != "" {
			timing.Category = hint.Category
		}
	}

	if !nowReady {
		nowTime = n.currentTime()
	}
	nowMS := nowTime.UnixMilli()

	key := timingSpanKey{
		engine:    n.engine,
		sessionID: sessionID,
		kind:      timing.Kind,
		id:        timing.ID,
	}

	n.mu.Lock()
	defer n.mu.Unlock()
	if n.generation != generation {
		return []opencode.Event{ev}
	}
	if n.open == nil {
		n.open = make(map[timingSpanKey]timingSpan)
	}
	n.pruneLocked(nowTime)

	if kind == messaging.TimingKindTool && timingToolName(payload) == "" {
		if cached, found := n.toolNames[key]; found && !(hasHint && hint.Category != "") {
			timing.Category = messaging.ToolCategory(cached.name)
		}
	}

	span, hasSpan := n.open[key]
	if hasSpan {
		if timing.ParentID == "" {
			timing.ParentID = span.parentID
		}
		if timing.Kind == messaging.TimingKindTool && timingToolName(payload) == "" && span.category != "" {
			timing.Category = span.category
		}
	}

	var sourceFromHint messaging.TimingSource
	if hasHint {
		sourceFromHint = effectiveTimingSource(&hint)
	}
	durationOnlyHint := hasHint && hint.DurationMS > 0 && hint.StartedAt == 0 && hint.CompletedAt == 0
	if durationOnlyHint && phase != timingPhaseEnd {
		timing.DurationMS = hint.DurationMS
		timing.Status = status
		timing.Source = sourceFromHint
		if timing.Source == "" {
			timing.Source = messaging.TimingSourceEngine
		}
		timing = messaging.NormalizeTiming(timing)
		ev.Timing = &timing
		return []opencode.Event{ev}
	}

	switch phase {
	case timingPhaseStart:
		startedAt := nowMS
		if hasHint && hint.StartedAt > 0 {
			startedAt = hint.StartedAt
		}
		source := messaging.TimingSourceDerived
		if sourceFromHint != "" {
			source = sourceFromHint
		}
		if hasSpan {
			startedAt = span.startedAt
			source = span.source
			timing.ParentID = span.parentID
			timing.Category = span.category
		} else {
			n.open[key] = timingSpan{
				startedAt: startedAt,
				openedAt:  nowTime,
				source:    source,
				parentID:  timing.ParentID,
				category:  timing.Category,
			}
		}
		timing.StartedAt = startedAt
		if hasHint && hint.CompletedAt > 0 {
			timing.CompletedAt = hint.CompletedAt
		}
		if hasHint && hint.DurationMS > 0 {
			timing.DurationMS = hint.DurationMS
		}
		timing.Status = messaging.TimingStatusRunning
		timing.Source = source
		timing = messaging.NormalizeTiming(timing)
		ev.Timing = &timing
		return []opencode.Event{ev}

	case timingPhaseProgress:
		startedAt := nowMS
		source := messaging.TimingSourceDerived
		if hasHint && hint.StartedAt > 0 {
			startedAt = hint.StartedAt
		}
		if sourceFromHint != "" {
			source = sourceFromHint
		}
		if hasSpan {
			startedAt = span.startedAt
			source = span.source
		} else {
			n.open[key] = timingSpan{
				startedAt: startedAt,
				openedAt:  nowTime,
				source:    source,
				parentID:  timing.ParentID,
				category:  timing.Category,
			}
		}
		timing.StartedAt = startedAt
		if hasHint && hint.CompletedAt > 0 {
			timing.CompletedAt = hint.CompletedAt
		}
		if hasHint && hint.DurationMS > 0 {
			timing.DurationMS = hint.DurationMS
		}
		timing.Status = messaging.TimingStatusRunning
		timing.Source = source
		timing = messaging.NormalizeTiming(timing)
		ev.Timing = &timing
		return []opencode.Event{ev}

	default:
		delete(n.open, key)
		var interrupted []opencode.Event
		if kind == messaging.TimingKindExecution {
			interrupted = n.interruptSessionLocked(sessionID)
		}

		var startedAt, completedAt, explicitDuration int64
		if !durationOnlyHint {
			if hasHint && hint.StartedAt > 0 {
				startedAt = hint.StartedAt
			} else if hasSpan {
				startedAt = span.startedAt
			}
			if hasHint && hint.CompletedAt > 0 {
				completedAt = hint.CompletedAt
			} else {
				completedAt = nowMS
			}
			if hasHint && hint.DurationMS > 0 {
				explicitDuration = hint.DurationMS
			}
		} else {
			explicitDuration = hint.DurationMS
		}

		var duration int64
		dropDuration := false
		switch {
		case startedAt > 0 && completedAt > 0 && completedAt < startedAt:
			logs.Debugf("agentd timing: drop inverted span %s/%s %s started=%d completed=%d",
				key.engine, key.sessionID, key.kind, startedAt, completedAt)
		case explicitDuration > 0:
			duration = explicitDuration
		case startedAt > 0 && completedAt > 0:
			duration = completedAt - startedAt
		}
		if duration > 0 && startedAt > 0 && completedAt > 0 {
			computed := completedAt - startedAt
			unitMismatch := hasTimestampUnitMismatch(startedAt, completedAt)
			explicitConflict := explicitDuration > 0 && computed > 0 &&
				(atLeastHundredFold(explicitDuration, computed) || atLeastHundredFold(computed, explicitDuration))
			if unitMismatch || explicitConflict {
				logs.Debugf("agentd timing: drop unreliable duration %s/%s %s started=%d completed=%d duration=%d explicit=%d",
					key.engine, key.sessionID, key.kind, startedAt, completedAt, duration, explicitDuration)
				duration = 0
				dropDuration = true
			}
		}

		source := messaging.TimingSourceDerived
		if hasSpan {
			source = span.source
		}
		if sourceFromHint != "" {
			source = sourceFromHint
		}
		timing.StartedAt = startedAt
		timing.CompletedAt = completedAt
		timing.DurationMS = duration
		timing.Status = status
		timing.Source = source
		timing = messaging.NormalizeTiming(timing)
		if dropDuration {
			timing.DurationMS = 0
		}
		ev.Timing = &timing
		return append([]opencode.Event{ev}, interrupted...)
	}
}

func classifyTimingEvent(eventType string) (messaging.TimingKind, timingPhase, string, bool) {
	var prefix string
	var kind messaging.TimingKind
	switch {
	case strings.HasPrefix(eventType, "session.execution."):
		prefix, kind = "session.execution.", messaging.TimingKindExecution
	case strings.HasPrefix(eventType, "session.step."):
		prefix, kind = "session.step.", messaging.TimingKindTurn
	case strings.HasPrefix(eventType, "session.tool."):
		prefix, kind = "session.tool.", messaging.TimingKindTool
	case strings.HasPrefix(eventType, "session.reasoning."):
		prefix, kind = "session.reasoning.", messaging.TimingKindReasoning
	case strings.HasPrefix(eventType, "session.text."):
		prefix, kind = "session.text.", messaging.TimingKindText
	default:
		return "", 0, "", false
	}

	action := strings.TrimPrefix(eventType, prefix)
	switch kind {
	case messaging.TimingKindExecution:
		switch action {
		case "started":
			return kind, timingPhaseStart, messaging.TimingStatusRunning, true
		case "succeeded":
			return kind, timingPhaseEnd, messaging.TimingStatusCompleted, true
		case "failed":
			return kind, timingPhaseEnd, messaging.TimingStatusFailed, true
		case "interrupted":
			return kind, timingPhaseEnd, messaging.TimingStatusInterrupted, true
		}
	case messaging.TimingKindTurn:
		switch action {
		case "started":
			return kind, timingPhaseStart, messaging.TimingStatusRunning, true
		case "ended":
			return kind, timingPhaseEnd, messaging.TimingStatusCompleted, true
		case "failed":
			return kind, timingPhaseEnd, messaging.TimingStatusFailed, true
		}
	case messaging.TimingKindTool:
		switch action {
		case "called":
			return kind, timingPhaseStart, messaging.TimingStatusRunning, true
		case "progress":
			return kind, timingPhaseProgress, messaging.TimingStatusRunning, true
		case "success":
			return kind, timingPhaseEnd, messaging.TimingStatusCompleted, true
		case "failed":
			return kind, timingPhaseEnd, messaging.TimingStatusFailed, true
		}
	case messaging.TimingKindReasoning, messaging.TimingKindText:
		switch action {
		case "started":
			return kind, timingPhaseStart, messaging.TimingStatusRunning, true
		case "delta":
			return kind, timingPhaseProgress, messaging.TimingStatusRunning, true
		case "ended":
			return kind, timingPhaseEnd, messaging.TimingStatusCompleted, true
		case "failed":
			return kind, timingPhaseEnd, messaging.TimingStatusFailed, true
		}
	}
	return "", 0, "", false
}

func timingSkeleton(
	ev opencode.Event,
	kind messaging.TimingKind,
	payload timingEventPayload,
	hint *messaging.EventTiming,
) (messaging.EventTiming, string, bool) {
	sessionID := ev.SessionID
	if sessionID == "" {
		sessionID = payload.SessionID
	}

	switch kind {
	case messaging.TimingKindExecution:
		if sessionID == "" {
			return messaging.EventTiming{}, sessionID, false
		}
		return messaging.EventTiming{Kind: kind, ID: sessionID}, sessionID, true
	case messaging.TimingKindTurn:
		if payload.AssistantMessageID == "" {
			return messaging.EventTiming{}, sessionID, false
		}
		return messaging.EventTiming{Kind: kind, ID: payload.AssistantMessageID}, sessionID, true
	case messaging.TimingKindTool:
		if payload.ID == "" {
			return messaging.EventTiming{}, sessionID, false
		}
		category := ""
		if name := timingToolName(payload); name != "" {
			category = messaging.ToolCategory(name)
		} else if hint != nil && hint.Category != "" {
			category = hint.Category
		} else {
			category = messaging.ToolCategory("")
		}
		timing := messaging.EventTiming{
			Kind:     kind,
			ID:       payload.ID,
			ParentID: payload.AssistantMessageID,
			Category: category,
		}
		if timing.ParentID == "" && hint != nil {
			timing.ParentID = hint.ParentID
		}
		return timing, sessionID, true
	case messaging.TimingKindReasoning, messaging.TimingKindText:
		if payload.AssistantMessageID == "" {
			return messaging.EventTiming{}, sessionID, false
		}
		timing := messaging.EventTiming{
			Kind:     kind,
			ID:       messaging.PartTimingID(payload.AssistantMessageID, kind, payload.Ordinal),
			ParentID: payload.AssistantMessageID,
		}
		return timing, sessionID, true
	}
	return messaging.EventTiming{}, sessionID, false
}

func timingToolName(payload timingEventPayload) string {
	if payload.Name != "" {
		return payload.Name
	}
	if payload.ToolName != "" {
		return payload.ToolName
	}
	return payload.Tool
}

const (
	unixSecondsMin = int64(1_000_000_000)
	unixMillisMin  = int64(100_000_000_000)
)

func isUnixSecondsTimestamp(timestamp int64) bool {
	return timestamp >= unixSecondsMin && timestamp < unixMillisMin
}

func isUnixMillisTimestamp(timestamp int64) bool {
	return timestamp >= unixMillisMin
}

func hasTimestampUnitMismatch(startedAt, completedAt int64) bool {
	return (isUnixSecondsTimestamp(startedAt) && isUnixMillisTimestamp(completedAt)) ||
		(isUnixMillisTimestamp(startedAt) && isUnixSecondsTimestamp(completedAt))
}

func atLeastHundredFold(a, b int64) bool {
	if a <= 0 || b <= 0 {
		return false
	}
	return a/b >= 100
}

func effectiveTimingSource(hint *messaging.EventTiming) messaging.TimingSource {
	if hint == nil {
		return ""
	}
	if hint.Source != "" {
		return hint.Source
	}
	if hint.StartedAt > 0 || hint.CompletedAt > 0 || hint.DurationMS > 0 {
		return messaging.TimingSourceEngine
	}
	return ""
}
