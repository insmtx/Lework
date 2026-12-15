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
func Summary(rows []store.UsageTurn, groupBy string, loc *time.Location) (Totals, []Bucket, Known) {
	if loc == nil {
		loc = time.UTC
	}
	totals := Totals{Costs: []Cost{}}
	known := Known{}
	sessions := make(map[string]struct{})
	costs := make(map[string]int64)
	buckets := make(map[string]*bucketAcc)
	bucketSessions := make(map[string]map[string]struct{})

	for _, row := range rows {
		if row.InputTokens != nil || row.OutputTokens != nil || row.ReasoningTokens != nil ||
			row.CacheReadTokens != nil || row.CacheWriteTokens != nil {
			known.Tokens = true
		}
		totals.Turns++
		totals.RuntimeMS += row.DurationMS
		addTokens(&totals, row)
		if row.CostMicros != nil {
			known.Cost = true
			costs[row.CostCurrency] += *row.CostMicros
		}
		sessions[row.NodeID+"/"+row.SessionID] = struct{}{}

		key := bucketKey(row, groupBy, loc)
		acc, ok := buckets[key]
		if !ok {
			acc = &bucketAcc{Costs: make(map[string]int64)}
			buckets[key] = acc
			bucketSessions[key] = make(map[string]struct{})
		}
		acc.Turns++
		acc.RuntimeMS += row.DurationMS
		if row.CostMicros != nil {
			acc.Costs[row.CostCurrency] += *row.CostMicros
		}
		bucketSessions[key][row.NodeID+"/"+row.SessionID] = struct{}{}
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
func AggregateSessions(rows []store.UsageTurn) map[Key]SessionAggregate {
	out := make(map[Key]SessionAggregate)
	for _, row := range rows {
		key := Key{NodeID: row.NodeID, SessionID: row.SessionID}
		acc := out[key]
		if acc.Costs == nil {
			acc.Costs = []Cost{}
		}
		acc.Turns++
		acc.RuntimeMS += row.DurationMS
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
