package usage

import (
	"sort"
	"time"

	"github.com/insmtx/lework/backend/internal/controlplane/store"
)

// Totals 是某段范围内轮次聚合后的读数；金额按币种并列，不换汇。
type Totals struct {
	Turns            int64 `json:"turns"`
	RuntimeMS        int64 `json:"runtime_ms"`
	Sessions         int64 `json:"sessions"`
	InputTokens      int64 `json:"input_tokens"`
	OutputTokens     int64 `json:"output_tokens"`
	ReasoningTokens  int64 `json:"reasoning_tokens"`
	CacheReadTokens  int64 `json:"cache_read_tokens"`
	CacheWriteTokens int64 `json:"cache_write_tokens"`
	// Costs 永不为 nil 之外的空语义：没有成本时为空切片。
	Costs []Cost `json:"costs"`
	// 单一币种时同时给出扁平字段，方便前端一行展示。
	CostMicros   int64  `json:"cost_micros,omitempty"`
	CostCurrency string `json:"cost_currency,omitempty"`
}

// Cost 是单一币种的累计金额。
type Cost struct {
	Currency string `json:"currency"`
	Micros   int64  `json:"micros"`
}

// Bucket 是某个分组键的聚合；Key 的含义随 group_by 变化。
type Bucket struct {
	Key          string `json:"key"`
	Turns        int64  `json:"turns"`
	RuntimeMS    int64  `json:"runtime_ms"`
	Sessions     int64  `json:"sessions"`
	Costs        []Cost `json:"costs"`
	CostMicros   int64  `json:"cost_micros,omitempty"`
	CostCurrency string `json:"cost_currency,omitempty"`
}

// Known 告诉前端哪些指标确实有值，决定显示数字还是破折号。
type Known struct {
	Tokens bool `json:"tokens"`
	Cost   bool `json:"cost"`
}

// Key 是会话聚合的定位键。
type Key struct {
	NodeID    string
	SessionID string
}

// SessionAggregate 是单个会话在范围内派生出的读数。
type SessionAggregate struct {
	Turns            int64
	RuntimeMS        int64
	KnownTokens      bool
	KnownCost        bool
	InputTokens      int64
	OutputTokens     int64
	ReasoningTokens  int64
	CacheReadTokens  int64
	CacheWriteTokens int64
	Costs            []Cost
	FirstTurnAt      *time.Time
	LastTurnAt       *time.Time
}

// Summary 汇总范围内的轮次，并按 groupBy 分桶。
//
// rows 需包含完整父子树；match 只决定哪些轮次计入筛选结果，父子抑制仍在完整
// 树上计算。运行时长取贡献段并按时间桶切分；轮次数、token、成本与会话数按
// 开始时间落在窗口内且匹配筛选的原始轮次统计。
func Summary(
	rows []store.UsageTurn,
	groupBy string,
	loc *time.Location,
	window Window,
	match func(store.UsageTurn) bool,
) (Totals, []Bucket, Known) {
	if loc == nil {
		loc = time.UTC
	}
	totals := Totals{Costs: []Cost{}}
	known := Known{}
	sessions := make(map[string]struct{})
	costs := make(map[string]int64)
	buckets := make(map[string]*bucketAcc)
	bucketSessions := make(map[string]map[string]struct{})

	ensureBucket := func(key string) *bucketAcc {
		acc, ok := buckets[key]
		if !ok {
			acc = &bucketAcc{Costs: make(map[string]int64)}
			buckets[key] = acc
			bucketSessions[key] = make(map[string]struct{})
		}
		return acc
	}

	for _, row := range rows {
		if !inWindow(row.StartedAt, window) || (match != nil && !match(row)) {
			continue
		}
		if row.InputTokens != nil || row.OutputTokens != nil || row.ReasoningTokens != nil ||
			row.CacheReadTokens != nil || row.CacheWriteTokens != nil {
			known.Tokens = true
		}
		totals.Turns++
		addTokens(&totals, row)
		if row.CostMicros != nil {
			known.Cost = true
			costs[row.CostCurrency] += *row.CostMicros
		}
		sessions[row.NodeID+"/"+row.SessionID] = struct{}{}

		key := bucketKey(row, groupBy, loc)
		acc := ensureBucket(key)
		acc.Turns++
		if row.CostMicros != nil {
			acc.Costs[row.CostCurrency] += *row.CostMicros
		}
		bucketSessions[key][row.NodeID+"/"+row.SessionID] = struct{}{}
	}

	addRuntime := func(key string, ms int64) {
		totals.RuntimeMS += ms
		ensureBucket(key).RuntimeMS += ms
	}
	for _, seg := range runtimeSegments(rows, window) {
		if match != nil && !match(seg.Row) {
			continue
		}
		addSegmentRuntime(seg, groupBy, loc, addRuntime)
	}

	totals.Sessions = int64(len(sessions))
	totals.Costs = costList(costs)
	totals.CostMicros, totals.CostCurrency = singleCost(totals.Costs)

	out := make([]Bucket, 0, len(buckets))
	for key, acc := range buckets {
		bucket := Bucket{
			Key:       key,
			Turns:     acc.Turns,
			RuntimeMS: acc.RuntimeMS,
			Sessions:  int64(len(bucketSessions[key])),
			Costs:     costList(acc.Costs),
		}
		bucket.CostMicros, bucket.CostCurrency = singleCost(bucket.Costs)
		out = append(out, bucket)
	}
	sort.Slice(out, func(i, j int) bool {
		if groupBy == "" || groupBy == "day" || groupBy == "hour" {
			return out[i].Key < out[j].Key
		}
		if out[i].RuntimeMS != out[j].RuntimeMS {
			return out[i].RuntimeMS > out[j].RuntimeMS
		}
		return out[i].Key < out[j].Key
	})
	return totals, out, known
}

func inWindow(at time.Time, window Window) bool {
	if !window.From.IsZero() && at.Before(window.From) {
		return false
	}
	if !window.To.IsZero() && !at.Before(window.To) {
		return false
	}
	return true
}

// addSegmentRuntime 把运行时段计入汇总桶；日/小时分组按本地边界切开，
// 跨桶的时段不会全部算在开始时刻所在桶。
func addSegmentRuntime(seg runtimeSegment, groupBy string, loc *time.Location, add func(string, int64)) {
	if groupBy != "day" && groupBy != "hour" {
		add(bucketKey(seg.Row, groupBy, loc), seg.End.Sub(seg.Start).Milliseconds())
		return
	}
	cur := seg.Start.In(loc)
	end := seg.End
	for cur.Before(end) {
		var next time.Time
		if groupBy == "hour" {
			next = time.Date(cur.Year(), cur.Month(), cur.Day(), cur.Hour()+1, 0, 0, 0, loc)
		} else {
			next = time.Date(cur.Year(), cur.Month(), cur.Day()+1, 0, 0, 0, 0, loc)
		}
		pieceEnd := end
		if next.Before(pieceEnd) {
			pieceEnd = next
		}
		if ms := pieceEnd.Sub(cur).Milliseconds(); ms > 0 {
			if groupBy == "hour" {
				add(cur.Format("2006-01-02T15:00"), ms)
			} else {
				add(cur.Format("2006-01-02"), ms)
			}
		}
		cur = pieceEnd.In(loc)
	}
}

func bucketKey(row store.UsageTurn, groupBy string, loc *time.Location) string {
	switch groupBy {
	case "project":
		return row.ProjectKey
	case "node":
		return row.NodeID
	case "model":
		if row.ModelProvider == "" {
			return row.ModelID
		}
		if row.ModelID == "" {
			return row.ModelProvider
		}
		return row.ModelProvider + "/" + row.ModelID
	case "engine":
		return row.Engine
	case "hour":
		return row.StartedAt.In(loc).Format("2006-01-02T15:00")
	default:
		return row.StartedAt.In(loc).Format("2006-01-02")
	}
}

type bucketAcc struct {
	Turns     int64
	RuntimeMS int64
	Costs     map[string]int64
}

// addTokens 把可空 token 列累加；nil 保持未知，不当作 0 覆盖判断。
func addTokens(totals *Totals, row store.UsageTurn) {
	if row.InputTokens != nil {
		totals.InputTokens += *row.InputTokens
	}
	if row.OutputTokens != nil {
		totals.OutputTokens += *row.OutputTokens
	}
	if row.ReasoningTokens != nil {
		totals.ReasoningTokens += *row.ReasoningTokens
	}
	if row.CacheReadTokens != nil {
		totals.CacheReadTokens += *row.CacheReadTokens
	}
	if row.CacheWriteTokens != nil {
		totals.CacheWriteTokens += *row.CacheWriteTokens
	}
}

func costList(costs map[string]int64) []Cost {
	out := make([]Cost, 0, len(costs))
	for currency, micros := range costs {
		out = append(out, Cost{Currency: currency, Micros: micros})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Currency < out[j].Currency })
	return out
}

// singleCost 在只有一个币种时回填扁平字段；多币种交给前端逐行展示。
func singleCost(costs []Cost) (int64, string) {
	if len(costs) != 1 {
		return 0, ""
	}
	return costs[0].Micros, costs[0].Currency
}

// AggregateSessions 按会话累计轮次读数，供会话列表与详情复用。
//
// rows 需包含完整父子树；match 只决定哪些轮次计入筛选结果。RuntimeMS 是该
// 会话所在子树的去重总运行时间；轮次数、token、成本只汇总该会话自身开始于
// 窗口内且匹配筛选的轮次。
func AggregateSessions(
	rows []store.UsageTurn,
	window Window,
	match func(store.UsageTurn) bool,
) map[Key]SessionAggregate {
	out := make(map[Key]SessionAggregate)
	children := make(map[Key][]Key)
	parentOf := make(map[Key]Key)
	for _, row := range rows {
		key := Key{NodeID: row.NodeID, SessionID: row.SessionID}
		if row.ParentID != "" {
			if _, ok := parentOf[key]; !ok {
				parentOf[key] = Key{NodeID: row.NodeID, SessionID: row.ParentID}
			}
		}
		if !inWindow(row.StartedAt, window) || (match != nil && !match(row)) {
			continue
		}
		acc := out[key]
		if acc.Costs == nil {
			acc.Costs = []Cost{}
		}
		acc.Turns++
		if row.InputTokens != nil || row.OutputTokens != nil || row.ReasoningTokens != nil ||
			row.CacheReadTokens != nil || row.CacheWriteTokens != nil {
			acc.KnownTokens = true
		}
		acc.InputTokens += int64Ptr(row.InputTokens)
		acc.OutputTokens += int64Ptr(row.OutputTokens)
		acc.ReasoningTokens += int64Ptr(row.ReasoningTokens)
		acc.CacheReadTokens += int64Ptr(row.CacheReadTokens)
		acc.CacheWriteTokens += int64Ptr(row.CacheWriteTokens)
		if row.CostMicros != nil {
			acc.KnownCost = true
			acc.Costs = addCost(acc.Costs, row.CostCurrency, *row.CostMicros)
		}
		if acc.FirstTurnAt == nil || row.StartedAt.Before(*acc.FirstTurnAt) {
			at := row.StartedAt
			acc.FirstTurnAt = &at
		}
		if acc.LastTurnAt == nil || row.CompletedAt.After(*acc.LastTurnAt) {
			at := row.CompletedAt
			acc.LastTurnAt = &at
		}
		out[key] = acc
	}
	for child, parent := range parentOf {
		children[parent] = append(children[parent], child)
	}

	ownRuntime := make(map[Key]int64)
	for _, seg := range runtimeSegments(rows, window) {
		key := Key{NodeID: seg.Row.NodeID, SessionID: seg.Row.SessionID}
		ownRuntime[key] += seg.End.Sub(seg.Start).Milliseconds()
	}
	subtree := make(map[Key]int64)
	var subtreeRuntime func(Key, map[Key]bool) int64
	subtreeRuntime = func(key Key, visiting map[Key]bool) int64 {
		if total, ok := subtree[key]; ok {
			return total
		}
		if visiting[key] {
			return 0
		}
		visiting[key] = true
		total := ownRuntime[key]
		for _, child := range children[key] {
			total += subtreeRuntime(child, visiting)
		}
		delete(visiting, key)
		subtree[key] = total
		return total
	}
	for key, acc := range out {
		acc.RuntimeMS = subtreeRuntime(key, make(map[Key]bool))
		out[key] = acc
	}
	return out
}

func int64Ptr(value *int64) int64 {
	if value == nil {
		return 0
	}
	return *value
}

func addCost(costs []Cost, currency string, micros int64) []Cost {
	for i := range costs {
		if costs[i].Currency == currency {
			costs[i].Micros += micros
			return costs
		}
	}
	return append(costs, Cost{Currency: currency, Micros: micros})
}
