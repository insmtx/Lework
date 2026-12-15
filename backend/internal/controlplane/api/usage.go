package api

import (
	"encoding/base64"
	"errors"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/insmtx/lework/backend/internal/controlplane/authz"
	"github.com/insmtx/lework/backend/internal/controlplane/store"
	"github.com/insmtx/lework/backend/internal/controlplane/usage"
)

// usageQueryParams 是一次用量查询的公共参数。
type usageQueryParams struct {
	from    time.Time
	to      time.Time
	loc     *time.Location
	filter  store.UsageFilter
	visible []string
	// empty 表示当前身份没有任何可见节点；直接回空结果，不能把空当「全部」。
	empty bool
}

// usageRangeView 回显查询范围，前端据此渲染时间轴。
type usageRangeView struct {
	From string `json:"from"`
	To   string `json:"to"`
	TZ   string `json:"tz"`
}

type usageSummaryResponse struct {
	Range   usageRangeView `json:"range"`
	Totals  usage.Totals   `json:"totals"`
	Buckets []usage.Bucket `json:"buckets"`
	Known   usage.Known    `json:"known"`
}

type usageSessionRow struct {
	NodeID           string       `json:"node_id"`
	SessionID        string       `json:"session_id"`
	ParentID         string       `json:"parent_id,omitempty"`
	ProjectKey       string       `json:"project_key"`
	Title            string       `json:"title"`
	Engine           string       `json:"engine"`
	ModelProvider    string       `json:"model_provider,omitempty"`
	ModelID          string       `json:"model_id,omitempty"`
	FirstTurnAt      *time.Time   `json:"first_turn_at,omitempty"`
	LastTurnAt       *time.Time   `json:"last_turn_at,omitempty"`
	TurnCount        int64        `json:"turn_count"`
	RuntimeMS        int64        `json:"runtime_ms"`
	InputTokens      int64        `json:"input_tokens"`
	OutputTokens     int64        `json:"output_tokens"`
	ReasoningTokens  int64        `json:"reasoning_tokens"`
	CacheReadTokens  int64        `json:"cache_read_tokens"`
	CacheWriteTokens int64        `json:"cache_write_tokens"`
	Costs            []usage.Cost `json:"costs"`
	TokensKnown      bool         `json:"tokens_known"`
	CostKnown        bool         `json:"cost_known"`
	LastSeenAt       time.Time    `json:"last_seen_at"`
}

type usageSessionsResponse struct {
	Sessions []usageSessionRow `json:"sessions"`
	Total    int               `json:"total"`
}

type usageSessionDetailResponse struct {
	Session    usageSessionRow `json:"session"`
	Totals     usage.Totals    `json:"totals"`
	Reported   *usage.UsageSum `json:"reported,omitempty"`
	Computed   *usage.UsageSum `json:"computed"`
	Diff       *usage.Diff     `json:"diff,omitempty"`
	SyncedAt   time.Time       `json:"synced_at"`
	LastSeenAt time.Time       `json:"last_seen_at"`
}

type usageTurnRow struct {
	TurnID           string     `json:"turn_id"`
	MessageID        string     `json:"message_id"`
	PromptMessageID  *string    `json:"prompt_message_id,omitempty"`
	PromptAt         *time.Time `json:"prompt_at,omitempty"`
	StartedAt        time.Time  `json:"started_at"`
	CompletedAt      time.Time  `json:"completed_at"`
	DurationMS       int64      `json:"duration_ms"`
	Copied           bool       `json:"copied"`
	ModelProvider    string     `json:"model_provider,omitempty"`
	ModelID          string     `json:"model_id,omitempty"`
	Engine           string     `json:"engine"`
	Finish           string     `json:"finish,omitempty"`
	Outcome          string     `json:"outcome,omitempty"`
	InputTokens      *int64     `json:"input_tokens,omitempty"`
	OutputTokens     *int64     `json:"output_tokens,omitempty"`
	ReasoningTokens  *int64     `json:"reasoning_tokens,omitempty"`
	CacheReadTokens  *int64     `json:"cache_read_tokens,omitempty"`
	CacheWriteTokens *int64     `json:"cache_write_tokens,omitempty"`
	CostMicros       *int64     `json:"cost_micros,omitempty"`
	CostCurrency     string     `json:"cost_currency,omitempty"`
}

type usageTurnsResponse struct {
	Turns []usageTurnRow `json:"turns"`
	Next  string         `json:"next,omitempty"`
}

type usageStatusNode struct {
	NodeID         string     `json:"node_id"`
	Name           string     `json:"name"`
	Online         bool       `json:"online"`
	LastStartedAt  time.Time  `json:"last_started_at"`
	LastFinishedAt *time.Time `json:"last_finished_at,omitempty"`
	LastError      string     `json:"last_error,omitempty"`
	SessionsSeen   int        `json:"sessions_seen"`
	SessionsFailed int        `json:"sessions_failed"`
	ListTruncated  bool       `json:"list_truncated"`
}

type usageLeaseView struct {
	Owner string     `json:"owner,omitempty"`
	Until *time.Time `json:"until,omitempty"`
	Idle  bool       `json:"idle"`
}

type usageDataRangeView struct {
	Earliest *time.Time `json:"earliest,omitempty"`
	Latest   *time.Time `json:"latest,omitempty"`
}

type usageStatusResponse struct {
	Nodes     []usageStatusNode  `json:"nodes"`
	Leader    usageLeaseView     `json:"leader"`
	DataRange usageDataRangeView `json:"data_range"`
}

// usageGroupBy 限定合法的分桶维度，未知值直接 400 而不是静默按天。
var usageGroupBy = map[string]struct{}{
	"day": {}, "hour": {}, "project": {}, "node": {}, "model": {}, "engine": {},
}

// parseUsageQuery 解析 from/to/tz 与各过滤条件，并落到当前身份的可见节点。
func (a *API) parseUsageQuery(w http.ResponseWriter, r *http.Request) (usageQueryParams, bool) {
	q := r.URL.Query()
	var out usageQueryParams

	from, err := time.Parse(time.RFC3339, q.Get("from"))
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_range", "from must be RFC3339")
		return out, false
	}
	to, err := time.Parse(time.RFC3339, q.Get("to"))
	if err != nil || !to.After(from) {
		writeAPIError(w, http.StatusBadRequest, "invalid_range", "to must be RFC3339 and after from")
		return out, false
	}
	out.from, out.to = from, to

	out.loc = time.UTC
	tz := strings.TrimSpace(q.Get("tz"))
	// 0.18.32 及更早的桌面端把分页参数拼进了 tz（Asia/Shanghai?limit=50），
	// 截掉多余部分继续分桶；这类请求丢失的 limit 本来也会落回默认值。
	if cut, _, found := strings.Cut(tz, "?"); found {
		tz = strings.TrimSpace(cut)
	}
	if tz != "" {
		loc, err := time.LoadLocation(tz)
		if err != nil {
			// 部分设备（如 Hermes）上报的是 GMT+08:00 这类固定偏移，不是 IANA
			// 名称；偏移本身足够分桶，退到 FixedZone 而不是整页 400。
			loc, err = fixedZone(tz)
		}
		if err != nil {
			writeAPIError(w, http.StatusBadRequest, "invalid_tz", "unknown time zone")
			return out, false
		}
		out.loc = loc
	}

	visibleMap, err := authz.VisibleNodeIDs(r.Context(), a.store, a.principal(r))
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "internal error")
		return out, false
	}
	out.visible = make([]string, 0, len(visibleMap))
	for id := range visibleMap {
		out.visible = append(out.visible, id)
	}
	sort.Strings(out.visible)

	if node := q.Get("node"); node != "" {
		if _, ok := visibleMap[node]; !ok {
			writeAPIError(w, http.StatusNotFound, "not_found", "node not found")
			return out, false
		}
		out.visible = []string{node}
	}
	out.empty = len(out.visible) == 0

	includeChildren := true
	if raw := q.Get("include_children"); raw != "" {
		parsed, ok := parseBoolParam(raw)
		if !ok {
			writeAPIError(w, http.StatusBadRequest, "invalid_bool", "include_children must be a boolean")
			return out, false
		}
		includeChildren = parsed
	}
	includeCopied, ok := parseBoolParam(q.Get("include_copied"))
	if !ok {
		writeAPIError(w, http.StatusBadRequest, "invalid_bool", "include_copied must be a boolean")
		return out, false
	}

	out.filter = store.UsageFilter{
		From:            from,
		To:              to,
		NodeIDs:         out.visible,
		ProjectKey:      q.Get("project"),
		Engine:          q.Get("engine"),
		IncludeChildren: includeChildren,
		IncludeCopied:   includeCopied,
	}
	if model := q.Get("model"); model != "" {
		if provider, id, found := strings.Cut(model, "/"); found {
			out.filter.ModelProvider, out.filter.ModelID = provider, id
		} else {
			out.filter.ModelID = model
		}
	}
	return out, true
}

// usageContextFilter 去掉维度筛选但保留时间窗、节点可见性、子会话与 copied 条件，
// 让父子抑制在完整会话树上计算，再由 usageDimensionMatch 筛出目标维度。
func usageContextFilter(filter store.UsageFilter) store.UsageFilter {
	filter.ProjectKey = ""
	filter.Engine = ""
	filter.ModelProvider = ""
	filter.ModelID = ""
	return filter
}

// usageDimensionMatch 与 applyUsageFilter 的维度过滤语义保持一致。
func usageDimensionMatch(filter store.UsageFilter) func(store.UsageTurn) bool {
	if filter.ProjectKey == "" && filter.Engine == "" && filter.ModelProvider == "" && filter.ModelID == "" {
		return nil
	}
	return func(row store.UsageTurn) bool {
		if filter.ProjectKey != "" && row.ProjectKey != filter.ProjectKey {
			return false
		}
		if filter.Engine != "" && row.Engine != filter.Engine {
			return false
		}
		if filter.ModelProvider != "" && row.ModelProvider != filter.ModelProvider {
			return false
		}
		if filter.ModelID != "" && filter.ModelProvider == "" && row.ModelID != filter.ModelID {
			return false
		}
		return true
	}
}

// fixedZone 解析设备上报的固定偏移时区，如 GMT+8、UTC+08:00、+0800。
// 这类值不是 IANA 名称，但偏移足以让用量按用户本地日期分桶。
func fixedZone(tz string) (*time.Location, error) {
	body := strings.TrimPrefix(strings.TrimPrefix(strings.ToUpper(tz), "GMT"), "UTC")
	if body == "" || (body[0] != '+' && body[0] != '-') {
		return nil, errors.New("not a fixed-offset zone")
	}
	sign := 1
	if body[0] == '-' {
		sign = -1
	}
	digits := strings.ReplaceAll(body[1:], ":", "")
	switch len(digits) {
	case 1:
		digits = "0" + digits + "00"
	case 2:
		digits += "00"
	case 4:
	default:
		return nil, errors.New("invalid offset")
	}
	hours, err := strconv.Atoi(digits[:2])
	if err != nil {
		return nil, err
	}
	minutes, err := strconv.Atoi(digits[2:])
	if err != nil || hours > 23 || minutes > 59 {
		return nil, errors.New("invalid offset")
	}
	return time.FixedZone(tz, sign*(hours*3600+minutes*60)), nil
}

func parseBoolParam(raw string) (bool, bool) {
	if raw == "" {
		return false, true
	}
	value, err := strconv.ParseBool(raw)
	if err != nil {
		return false, false
	}
	return value, true
}

func (a *API) handleUsageSummary(w http.ResponseWriter, r *http.Request) {
	query, ok := a.parseUsageQuery(w, r)
	if !ok {
		return
	}
	groupBy := r.URL.Query().Get("group_by")
	if groupBy == "" {
		groupBy = "day"
	}
	if _, ok := usageGroupBy[groupBy]; !ok {
		writeAPIError(w, http.StatusBadRequest, "invalid_group_by", "group_by must be day|hour|project|node|model|engine")
		return
	}

	response := usageSummaryResponse{
		Range:   usageRangeView{From: query.from.Format(time.RFC3339), To: query.to.Format(time.RFC3339), TZ: query.loc.String()},
		Totals:  usage.Totals{Costs: []usage.Cost{}},
		Buckets: []usage.Bucket{},
	}
	if !query.empty {
		rows, err := a.store.ListUsageTurnsRange(r.Context(), usageContextFilter(query.filter))
		if err != nil {
			writeAPIError(w, http.StatusInternalServerError, "internal_error", "internal error")
			return
		}
		response.Totals, response.Buckets, response.Known = usage.Summary(
			rows, groupBy, query.loc, usage.Window{From: query.from, To: query.to},
			usageDimensionMatch(query.filter),
		)
	}
	writeJSON(w, http.StatusOK, response)
}

func (a *API) handleUsageSessions(w http.ResponseWriter, r *http.Request) {
	query, ok := a.parseUsageQuery(w, r)
	if !ok {
		return
	}
	offset, limit, ok := parseUsagePage(w, r, 50)
	if !ok {
		return
	}
	response := usageSessionsResponse{Sessions: []usageSessionRow{}, Total: 0}
	if query.empty {
		writeJSON(w, http.StatusOK, response)
		return
	}

	sessions, err := a.store.ListUsageSessionsByNodes(r.Context(), query.visible)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "internal error")
		return
	}
	rows, err := a.store.ListUsageTurnsRange(r.Context(), usageContextFilter(query.filter))
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "internal error")
		return
	}
	aggregates := usage.AggregateSessions(
		rows, usage.Window{From: query.from, To: query.to}, usageDimensionMatch(query.filter),
	)

	views := make([]usageSessionRow, 0, len(sessions))
	for _, session := range sessions {
		if session.ParentID != "" && !query.filter.IncludeChildren {
			continue
		}
		if query.filter.ProjectKey != "" && session.ProjectKey != query.filter.ProjectKey {
			continue
		}
		if query.filter.Engine != "" && session.Engine != query.filter.Engine {
			continue
		}
		if query.filter.ModelID != "" && session.ModelID != query.filter.ModelID {
			continue
		}
		if query.filter.ModelProvider != "" && session.ModelProvider != query.filter.ModelProvider {
			continue
		}
		agg := aggregates[usage.Key{NodeID: session.NodeID, SessionID: session.SessionID}]
		if agg.Turns == 0 {
			continue
		}
		views = append(views, usageSessionRowFrom(session, agg))
	}
	sortUsageSessions(views, r.URL.Query().Get("order"))
	response.Total = len(views)
	views = sliceUsagePage(views, offset, limit)
	response.Sessions = views
	writeJSON(w, http.StatusOK, response)
}

func usageSessionRowFrom(session store.UsageSession, agg usage.SessionAggregate) usageSessionRow {
	costs := agg.Costs
	if costs == nil {
		costs = []usage.Cost{}
	}
	return usageSessionRow{
		NodeID:           session.NodeID,
		SessionID:        session.SessionID,
		ParentID:         session.ParentID,
		ProjectKey:       session.ProjectKey,
		Title:            session.Title,
		Engine:           session.Engine,
		ModelProvider:    session.ModelProvider,
		ModelID:          session.ModelID,
		FirstTurnAt:      agg.FirstTurnAt,
		LastTurnAt:       agg.LastTurnAt,
		TurnCount:        agg.Turns,
		RuntimeMS:        agg.RuntimeMS,
		InputTokens:      agg.InputTokens,
		OutputTokens:     agg.OutputTokens,
		ReasoningTokens:  agg.ReasoningTokens,
		CacheReadTokens:  agg.CacheReadTokens,
		CacheWriteTokens: agg.CacheWriteTokens,
		Costs:            costs,
		TokensKnown:      agg.KnownTokens,
		CostKnown:        agg.KnownCost,
		LastSeenAt:       session.LastSeenAt,
	}
}

// sortUsageSessions 按请求的维度排序；同值时用节点/会话 ID 保证稳定。
func sortUsageSessions(rows []usageSessionRow, order string) {
	sort.Slice(rows, func(i, j int) bool {
		switch order {
		case "runtime":
			if rows[i].RuntimeMS != rows[j].RuntimeMS {
				return rows[i].RuntimeMS > rows[j].RuntimeMS
			}
		case "cost":
			if costSum(rows[i].Costs) != costSum(rows[j].Costs) {
				return costSum(rows[i].Costs) > costSum(rows[j].Costs)
			}
		default:
			if lastActivity(rows[i]).After(lastActivity(rows[j])) {
				return true
			}
			if lastActivity(rows[j]).After(lastActivity(rows[i])) {
				return false
			}
		}
		if rows[i].NodeID != rows[j].NodeID {
			return rows[i].NodeID < rows[j].NodeID
		}
		return rows[i].SessionID < rows[j].SessionID
	})
}

func costSum(costs []usage.Cost) int64 {
	var sum int64
	for _, cost := range costs {
		sum += cost.Micros
	}
	return sum
}

func lastActivity(row usageSessionRow) time.Time {
	if row.LastTurnAt != nil {
		return *row.LastTurnAt
	}
	return row.LastSeenAt
}

func parseUsagePage(w http.ResponseWriter, r *http.Request, defaultLimit int) (int, int, bool) {
	offset := 0
	if raw := r.URL.Query().Get("offset"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 0 {
			writeAPIError(w, http.StatusBadRequest, "invalid_page", "offset must be non-negative")
			return 0, 0, false
		}
		offset = parsed
	}
	limit := defaultLimit
	if raw := r.URL.Query().Get("limit"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed <= 0 {
			writeAPIError(w, http.StatusBadRequest, "invalid_page", "limit must be positive")
			return 0, 0, false
		}
		limit = parsed
	}
	if limit > 200 {
		limit = 200
	}
	return offset, limit, true
}

func sliceUsagePage(rows []usageSessionRow, offset, limit int) []usageSessionRow {
	if offset >= len(rows) {
		return []usageSessionRow{}
	}
	end := offset + limit
	if end > len(rows) {
		end = len(rows)
	}
	return rows[offset:end]
}

func (a *API) handleUsageSessionDetail(w http.ResponseWriter, r *http.Request) {
	nodeID, sessionID := r.PathValue("nodeID"), r.PathValue("sessionID")
	stored, ok, err := a.store.GetUsageSession(r.Context(), nodeID, sessionID)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "internal error")
		return
	}
	if !ok {
		writeAPIError(w, http.StatusNotFound, "not_found", "session not found")
		return
	}
	q := r.URL.Query()
	includeChildren := true
	if raw := q.Get("include_children"); raw != "" {
		parsed, ok := parseBoolParam(raw)
		if !ok {
			writeAPIError(w, http.StatusBadRequest, "invalid_bool", "include_children must be a boolean")
			return
		}
		includeChildren = parsed
	}
	var rows []store.UsageTurn
	if includeChildren {
		rows, err = a.store.ListUsageTurnsForTree(r.Context(), nodeID, sessionID)
	} else {
		rows, err = a.store.ListUsageTurns(r.Context(), nodeID, sessionID)
	}
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "internal error")
		return
	}
	includeCopied, ok := parseBoolParam(q.Get("include_copied"))
	if !ok {
		writeAPIError(w, http.StatusBadRequest, "invalid_bool", "include_copied must be a boolean")
		return
	}
	filtered := make([]store.UsageTurn, 0, len(rows))
	parentRows := make([]store.UsageTurn, 0)
	for _, row := range rows {
		if row.Copied && !includeCopied {
			continue
		}
		filtered = append(filtered, row)
		if row.SessionID == sessionID {
			parentRows = append(parentRows, row)
		}
	}
	totals, _, _ := usage.Summary(filtered, "", time.UTC, usage.Window{}, nil)
	aggregates := usage.AggregateSessions(filtered, usage.Window{}, nil)
	agg := aggregates[usage.Key{NodeID: nodeID, SessionID: sessionID}]
	// 引擎自报与核对都按当前会话自身轮次比较，子树统计只用于展示。
	computed := usage.SumTurns(parentRows)
	reported := usage.ReportedUsage(stored)

	writeJSON(w, http.StatusOK, usageSessionDetailResponse{
		Session:    usageSessionRowFrom(stored, agg),
		Totals:     totals,
		Reported:   reported,
		Computed:   computed,
		Diff:       usage.DiffOf(reported, computed),
		SyncedAt:   stored.SyncedAt,
		LastSeenAt: stored.LastSeenAt,
	})
}

func (a *API) handleUsageTurns(w http.ResponseWriter, r *http.Request) {
	nodeID, sessionID := r.PathValue("nodeID"), r.PathValue("sessionID")
	limit := 100
	if raw := r.URL.Query().Get("limit"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed <= 0 {
			writeAPIError(w, http.StatusBadRequest, "invalid_page", "limit must be positive")
			return
		}
		limit = parsed
	}
	if limit > 500 {
		limit = 500
	}
	after, afterTurnID, ok := decodeUsageCursor(r.URL.Query().Get("cursor"))
	if !ok {
		writeAPIError(w, http.StatusBadRequest, "invalid_cursor", "cursor is invalid")
		return
	}
	rows, err := a.store.ListUsageTurnsPage(r.Context(), nodeID, sessionID, after, afterTurnID, limit)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "internal error")
		return
	}
	response := usageTurnsResponse{Turns: make([]usageTurnRow, 0, len(rows))}
	for _, row := range rows {
		response.Turns = append(response.Turns, usageTurnRowFrom(row))
	}
	if len(rows) == limit {
		last := rows[len(rows)-1]
		response.Next = encodeUsageCursor(last.StartedAt, last.TurnID)
	}
	writeJSON(w, http.StatusOK, response)
}

func usageTurnRowFrom(row store.UsageTurn) usageTurnRow {
	return usageTurnRow{
		TurnID:           row.TurnID,
		MessageID:        row.MessageID,
		PromptMessageID:  row.PromptMessageID,
		PromptAt:         row.PromptAt,
		StartedAt:        row.StartedAt,
		CompletedAt:      row.CompletedAt,
		DurationMS:       row.DurationMS,
		Copied:           row.Copied,
		ModelProvider:    row.ModelProvider,
		ModelID:          row.ModelID,
		Engine:           row.Engine,
		Finish:           row.Finish,
		Outcome:          row.Outcome,
		InputTokens:      row.InputTokens,
		OutputTokens:     row.OutputTokens,
		ReasoningTokens:  row.ReasoningTokens,
		CacheReadTokens:  row.CacheReadTokens,
		CacheWriteTokens: row.CacheWriteTokens,
		CostMicros:       row.CostMicros,
		CostCurrency:     row.CostCurrency,
	}
}

// encodeUsageCursor 把 (started_at, turn_id) 编成不透明游标；同步插入不会漂移。
func encodeUsageCursor(started time.Time, turnID string) string {
	raw := strconv.FormatInt(started.UnixNano(), 10) + "|" + turnID
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

func decodeUsageCursor(raw string) (time.Time, string, bool) {
	if raw == "" {
		return time.Time{}, "", true
	}
	decoded, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return time.Time{}, "", false
	}
	nanos, turnID, found := strings.Cut(string(decoded), "|")
	if !found || turnID == "" {
		return time.Time{}, "", false
	}
	value, err := strconv.ParseInt(nanos, 10, 64)
	if err != nil {
		return time.Time{}, "", false
	}
	return time.Unix(0, value).UTC(), turnID, true
}

func (a *API) handleUsageStatus(w http.ResponseWriter, r *http.Request) {
	visible, err := authz.VisibleNodeIDs(r.Context(), a.store, a.principal(r))
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "internal error")
		return
	}
	records, err := a.store.ListNodes(r.Context())
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "internal error")
		return
	}
	states, err := a.store.ListUsageSyncStates(r.Context())
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "internal error")
		return
	}
	stateByNode := make(map[string]store.UsageSyncState, len(states))
	for _, state := range states {
		stateByNode[state.NodeID] = state
	}
	response := usageStatusResponse{Nodes: []usageStatusNode{}}
	for _, rec := range records {
		if _, ok := visible[rec.ID]; !ok {
			continue
		}
		state := stateByNode[rec.ID]
		response.Nodes = append(response.Nodes, usageStatusNode{
			NodeID:         rec.ID,
			Name:           rec.Name,
			Online:         a.nodeConnected(rec),
			LastStartedAt:  state.LastStartedAt,
			LastFinishedAt: state.LastFinishedAt,
			LastError:      state.LastError,
			SessionsSeen:   state.SessionsSeen,
			SessionsFailed: state.SessionsFailed,
			ListTruncated:  state.ListTruncated,
		})
	}

	response.Leader.Idle = true
	if lease, ok, err := a.store.GetUsageLease(r.Context(), usage.LeaseName); err == nil && ok && lease.LeaseUntil != nil && lease.LeaseUntil.After(time.Now()) {
		response.Leader = usageLeaseView{Owner: lease.Owner, Until: lease.LeaseUntil, Idle: false}
	}
	earliest, latest, err := a.store.UsageDataRange(r.Context())
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "internal error")
		return
	}
	response.DataRange = usageDataRangeView{Earliest: earliest, Latest: latest}
	writeJSON(w, http.StatusOK, response)
}

type usageVerifyRequest struct {
	NodeID    string `json:"node_id"`
	SessionID string `json:"session_id"`
	Pages     int    `json:"pages"`
	Repair    bool   `json:"repair"`
}

func (a *API) handleUsageVerify(w http.ResponseWriter, r *http.Request) {
	var req usageVerifyRequest
	if err := decodeRequest(w, r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_body", "invalid request body")
		return
	}
	if req.NodeID == "" || req.SessionID == "" {
		writeAPIError(w, http.StatusBadRequest, "invalid_body", "node_id and session_id are required")
		return
	}
	visible, err := authz.VisibleNodeIDs(r.Context(), a.store, a.principal(r))
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "internal error")
		return
	}
	if _, ok := visible[req.NodeID]; !ok {
		writeAPIError(w, http.StatusNotFound, "not_found", "node not found")
		return
	}
	report, err := usage.Verify(r.Context(), a.store, a.router, usage.VerifyOptions{
		NodeID:         req.NodeID,
		SessionID:      req.SessionID,
		Pages:          req.Pages,
		Repair:         req.Repair,
		RequestTimeout: a.requestTimeout,
	})
	if err != nil {
		a.writeAgentError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, report)
}
