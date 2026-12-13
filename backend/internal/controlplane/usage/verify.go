package usage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/insmtx/lework/backend/internal/controlplane/store"
)

const (
	// defaultVerifyPages 与设计一致：单次核对默认只翻 20 页，避免撞上请求超时。
	defaultVerifyPages = 20
	// maxVerifyPages 是客户端可请求的硬上限。
	maxVerifyPages = 200
)

// VerifyOptions 是一次按需核对的输入。
type VerifyOptions struct {
	NodeID         string
	SessionID      string
	Pages          int
	Repair         bool
	RequestTimeout time.Duration
}

// UsageSum 是会话级 token/cost 汇总；Reported 为空表示引擎不提供。
type UsageSum struct {
	InputTokens      int64  `json:"input_tokens"`
	OutputTokens     int64  `json:"output_tokens"`
	ReasoningTokens  int64  `json:"reasoning_tokens"`
	CacheReadTokens  int64  `json:"cache_read_tokens"`
	CacheWriteTokens int64  `json:"cache_write_tokens"`
	CostMicros       int64  `json:"cost_micros"`
	CostCurrency     string `json:"cost_currency,omitempty"`
}

// Diff 是引擎自报与本地轮次求和之差；只在两者都有值时给出。
type Diff struct {
	InputTokens      int64 `json:"input_tokens"`
	OutputTokens     int64 `json:"output_tokens"`
	ReasoningTokens  int64 `json:"reasoning_tokens"`
	CacheReadTokens  int64 `json:"cache_read_tokens"`
	CacheWriteTokens int64 `json:"cache_write_tokens"`
	CostMicros       int64 `json:"cost_micros"`
}

// Mismatch 是一个轮次的一个字段与源端不一致。
type Mismatch struct {
	TurnID string `json:"turn_id"`
	Field  string `json:"field"`
	Stored any    `json:"stored"`
	Source any    `json:"source"`
}

// VerifyReport 是核对结果；extra 只报告、永不删除。
type VerifyReport struct {
	SourceTurns int        `json:"source_turns"`
	StoredTurns int        `json:"stored_turns"`
	Truncated   bool       `json:"truncated"`
	Missing     []string   `json:"missing"`
	Extra       []string   `json:"extra"`
	Mismatched  []Mismatch `json:"mismatched"`
	Reported    *UsageSum  `json:"reported,omitempty"`
	Computed    *UsageSum  `json:"computed,omitempty"`
	Diff        *Diff      `json:"diff,omitempty"`
	Repaired    bool       `json:"repaired"`
}

// Verify 直接对目标会话翻页重算，不经过 session.list，因此父子会话都能核对。
//
// extra（本地有、源端已不可见）只报告不删除：会话删除与 revert 都会让源端
// 不再返回，而「删除会话不删历史」是既有口径。
func Verify(ctx context.Context, st *store.Store, router RequestRouter, opts VerifyOptions) (VerifyReport, error) {
	report := VerifyReport{Missing: []string{}, Extra: []string{}, Mismatched: []Mismatch{}}
	if opts.NodeID == "" || opts.SessionID == "" {
		return report, errors.New("usage verify: node_id and session_id are required")
	}
	pages := opts.Pages
	if pages <= 0 {
		pages = defaultVerifyPages
	}
	if pages > maxVerifyPages {
		pages = maxVerifyPages
	}

	stored, found, err := st.GetUsageSession(ctx, opts.NodeID, opts.SessionID)
	if err != nil {
		return report, err
	}
	info := sessionInfo{ID: opts.SessionID}
	if found {
		info = sessionFromStored(stored)
	}
	messages, truncated, err := readMessages(ctx, router, opts.RequestTimeout, opts.NodeID, opts.SessionID, pages)
	if err != nil {
		return report, err
	}
	sourceTurns, _, _, _ := buildTurns(opts.NodeID, info, stored.ProjectKey, store.UsageSession{}, messages)
	storedTurns, err := st.ListUsageTurns(ctx, opts.NodeID, opts.SessionID)
	if err != nil {
		return report, err
	}

	report.SourceTurns = len(sourceTurns)
	report.StoredTurns = len(storedTurns)
	report.Truncated = truncated

	sourceByID := make(map[string]store.UsageTurn, len(sourceTurns))
	repairs := make([]store.UsageTurn, 0)
	for _, turn := range sourceTurns {
		sourceByID[turn.TurnID] = turn
	}
	storedByID := make(map[string]store.UsageTurn, len(storedTurns))
	for _, turn := range storedTurns {
		storedByID[turn.TurnID] = turn
	}
	for id, turn := range sourceByID {
		if _, ok := storedByID[id]; !ok {
			report.Missing = append(report.Missing, id)
			repairs = append(repairs, turn)
			continue
		}
		if fields := compareTurn(storedByID[id], turn); len(fields) > 0 {
			report.Mismatched = append(report.Mismatched, fields...)
			repairs = append(repairs, turn)
		}
	}
	for id := range storedByID {
		if _, ok := sourceByID[id]; !ok {
			report.Extra = append(report.Extra, id)
		}
	}
	sort.Strings(report.Missing)
	sort.Strings(report.Extra)
	sort.Slice(report.Mismatched, func(i, j int) bool {
		if report.Mismatched[i].TurnID != report.Mismatched[j].TurnID {
			return report.Mismatched[i].TurnID < report.Mismatched[j].TurnID
		}
		return report.Mismatched[i].Field < report.Mismatched[j].Field
	})

	report.Computed = SumTurns(sourceTurns)
	if found {
		report.Reported = ReportedUsage(stored)
	}
	report.Diff = DiffOf(report.Reported, report.Computed)

	if opts.Repair && len(repairs) > 0 {
		if err := st.UpsertUsageTurns(ctx, repairs); err != nil {
			return report, err
		}
		report.Repaired = true
	}
	return report, nil
}

// readMessages 从最新页向更旧翻页；核对不按 watermark 提前停，要的是完整窗口。
func readMessages(
	ctx context.Context,
	router RequestRouter,
	timeout time.Duration,
	nodeID, sessionID string,
	pages int,
) ([]messageInfo, bool, error) {
	var all []messageInfo
	cursor := ""
	for page := 0; page < pages; page++ {
		raw, err := callJSON(ctx, router, timeout, nodeID, "session.messages", messagesParams{
			SessionID: sessionID,
			Limit:     messagePageLimit,
			Cursor:    cursor,
		})
		if err != nil {
			return nil, false, fmt.Errorf("verify: read messages of %s: %w", sessionID, err)
		}
		var pageData messagePage
		if err := json.Unmarshal(raw, &pageData); err != nil {
			return nil, false, fmt.Errorf("verify: decode messages of %s: %w", sessionID, err)
		}
		all = append(pageData.Messages, all...)
		if pageData.Next == "" || pageData.Next == cursor {
			return all, false, nil
		}
		cursor = pageData.Next
	}
	return all, true, nil
}

// ReportedUsage 把会话自报汇总转成报告结构；全空时返回 nil。
func ReportedUsage(row store.UsageSession) *UsageSum {
	if row.ReportedCostMicros == nil && row.ReportedInputTokens == nil && row.ReportedOutputTokens == nil &&
		row.ReportedReasoningTokens == nil && row.ReportedCacheReadTokens == nil && row.ReportedCacheWriteTokens == nil {
		return nil
	}
	return &UsageSum{
		InputTokens:      int64Ptr(row.ReportedInputTokens),
		OutputTokens:     int64Ptr(row.ReportedOutputTokens),
		ReasoningTokens:  int64Ptr(row.ReportedReasoningTokens),
		CacheReadTokens:  int64Ptr(row.ReportedCacheReadTokens),
		CacheWriteTokens: int64Ptr(row.ReportedCacheWriteTokens),
		CostMicros:       int64Ptr(row.ReportedCostMicros),
		CostCurrency:     row.ReportedCostCurrency,
	}
}

// SumTurns 汇总轮次的 token 与成本（单币种；核对场景足够）。
func SumTurns(rows []store.UsageTurn) *UsageSum {
	sum := &UsageSum{}
	for _, row := range rows {
		sum.InputTokens += int64Ptr(row.InputTokens)
		sum.OutputTokens += int64Ptr(row.OutputTokens)
		sum.ReasoningTokens += int64Ptr(row.ReasoningTokens)
		sum.CacheReadTokens += int64Ptr(row.CacheReadTokens)
		sum.CacheWriteTokens += int64Ptr(row.CacheWriteTokens)
		sum.CostMicros += int64Ptr(row.CostMicros)
		if row.CostCurrency != "" {
			sum.CostCurrency = row.CostCurrency
		}
	}
	return sum
}

// DiffOf 计算引擎自报与本地求和的差；任一侧缺失时返回 nil。
func DiffOf(reported, computed *UsageSum) *Diff {
	if reported == nil || computed == nil {
		return nil
	}
	return &Diff{
		InputTokens:      reported.InputTokens - computed.InputTokens,
		OutputTokens:     reported.OutputTokens - computed.OutputTokens,
		ReasoningTokens:  reported.ReasoningTokens - computed.ReasoningTokens,
		CacheReadTokens:  reported.CacheReadTokens - computed.CacheReadTokens,
		CacheWriteTokens: reported.CacheWriteTokens - computed.CacheWriteTokens,
		CostMicros:       reported.CostMicros - computed.CostMicros,
	}
}

// compareTurn 逐字段比较本地轮次与源端重算结果。
func compareTurn(stored, source store.UsageTurn) []Mismatch {
	var out []Mismatch
	check := func(field string, storedValue, sourceValue any) {
		if fmt.Sprint(storedValue) != fmt.Sprint(sourceValue) {
			out = append(out, Mismatch{TurnID: source.TurnID, Field: field, Stored: storedValue, Source: sourceValue})
		}
	}
	check("started_at", stored.StartedAt.UnixMilli(), source.StartedAt.UnixMilli())
	check("completed_at", stored.CompletedAt.UnixMilli(), source.CompletedAt.UnixMilli())
	check("duration_ms", stored.DurationMS, source.DurationMS)
	check("copied", stored.Copied, source.Copied)
	check("model_provider", stored.ModelProvider, source.ModelProvider)
	check("model_id", stored.ModelID, source.ModelID)
	check("engine", stored.Engine, source.Engine)
	check("finish", stored.Finish, source.Finish)
	check("outcome", stored.Outcome, source.Outcome)
	check("input_tokens", ptrValue(stored.InputTokens), ptrValue(source.InputTokens))
	check("output_tokens", ptrValue(stored.OutputTokens), ptrValue(source.OutputTokens))
	check("reasoning_tokens", ptrValue(stored.ReasoningTokens), ptrValue(source.ReasoningTokens))
	check("cache_read_tokens", ptrValue(stored.CacheReadTokens), ptrValue(source.CacheReadTokens))
	check("cache_write_tokens", ptrValue(stored.CacheWriteTokens), ptrValue(source.CacheWriteTokens))
	check("cost_micros", ptrValue(stored.CostMicros), ptrValue(source.CostMicros))
	check("cost_currency", stored.CostCurrency, source.CostCurrency)
	return out
}

func ptrValue(value *int64) any {
	if value == nil {
		return nil
	}
	return *value
}
