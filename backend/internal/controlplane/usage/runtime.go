package usage

import (
	"sort"
	"time"

	"github.com/insmtx/lework/backend/internal/controlplane/store"
)

// Window 是查询时间范围 [From, To)；零值表示不裁剪。
type Window struct {
	From time.Time
	To   time.Time
}

type interval struct {
	start time.Time
	end   time.Time
}

// runtimeSegment 是一个轮次扣除后代覆盖后剩下的运行时段。
type runtimeSegment struct {
	Start time.Time
	End   time.Time
	Row   store.UsageTurn
}

// runtimeSegments 计算每行轮次的贡献时段：扣除所有后代会话的区间并集，
// 兄弟会话之间不互相扣除；可选裁剪到查询窗口。
func runtimeSegments(rows []store.UsageTurn, window Window) []runtimeSegment {
	sessionRows := make(map[Key][]int)
	parent := make(map[Key]Key)
	for i, row := range rows {
		key := Key{NodeID: row.NodeID, SessionID: row.SessionID}
		sessionRows[key] = append(sessionRows[key], i)
		if row.ParentID != "" {
			if _, ok := parent[key]; !ok {
				parent[key] = Key{NodeID: row.NodeID, SessionID: row.ParentID}
			}
		}
	}
	own := make(map[Key][]interval, len(sessionRows))
	for key, indexes := range sessionRows {
		for _, i := range indexes {
			row := rows[i]
			if !row.CompletedAt.After(row.StartedAt) {
				continue
			}
			own[key] = append(own[key], interval{start: row.StartedAt, end: row.CompletedAt})
		}
	}
	children := make(map[Key][]Key)
	for child, p := range parent {
		children[p] = append(children[p], child)
	}

	descendants := make(map[Key][]interval, len(sessionRows))
	var descendantUnion func(Key, map[Key]bool) []interval
	descendantUnion = func(key Key, visiting map[Key]bool) []interval {
		if intervals, ok := descendants[key]; ok {
			return intervals
		}
		if visiting[key] {
			return nil
		}
		visiting[key] = true
		var all []interval
		for _, child := range children[key] {
			all = append(all, own[child]...)
			all = append(all, descendantUnion(child, visiting)...)
		}
		delete(visiting, key)
		merged := mergeIntervals(all)
		descendants[key] = merged
		return merged
	}

	segments := make([]runtimeSegment, 0, len(rows))
	for _, row := range rows {
		if !row.CompletedAt.After(row.StartedAt) {
			continue
		}
		key := Key{NodeID: row.NodeID, SessionID: row.SessionID}
		parts := subtractIntervals(
			[]interval{{start: row.StartedAt, end: row.CompletedAt}},
			descendantUnion(key, make(map[Key]bool)),
		)
		for _, part := range parts {
			part, ok := clipInterval(part, window)
			if !ok {
				continue
			}
			segments = append(segments, runtimeSegment{Start: part.start, End: part.end, Row: row})
		}
	}
	return segments
}

func clipInterval(in interval, window Window) (interval, bool) {
	if !window.From.IsZero() && in.start.Before(window.From) {
		in.start = window.From
	}
	if !window.To.IsZero() && in.end.After(window.To) {
		in.end = window.To
	}
	if !in.end.After(in.start) {
		return interval{}, false
	}
	return in, true
}

func mergeIntervals(intervals []interval) []interval {
	if len(intervals) == 0 {
		return nil
	}
	sorted := append([]interval(nil), intervals...)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].start.Equal(sorted[j].start) {
			return sorted[i].end.Before(sorted[j].end)
		}
		return sorted[i].start.Before(sorted[j].start)
	})
	merged := make([]interval, 0, len(sorted))
	for _, current := range sorted {
		if !current.end.After(current.start) {
			continue
		}
		if len(merged) == 0 || current.start.After(merged[len(merged)-1].end) {
			merged = append(merged, current)
			continue
		}
		if current.end.After(merged[len(merged)-1].end) {
			merged[len(merged)-1].end = current.end
		}
	}
	return merged
}

func subtractIntervals(base, cut []interval) []interval {
	if len(base) == 0 {
		return nil
	}
	cut = mergeIntervals(cut)
	if len(cut) == 0 {
		return base
	}
	out := make([]interval, 0, len(base))
	for _, current := range base {
		start := current.start
		for _, c := range cut {
			if !c.end.After(start) {
				continue
			}
			if c.start.After(start) {
				end := c.start
				if end.After(current.end) {
					end = current.end
				}
				if end.After(start) {
					out = append(out, interval{start: start, end: end})
				}
			}
			if c.end.After(start) {
				start = c.end
			}
			if !start.Before(current.end) {
				break
			}
		}
		if start.Before(current.end) {
			out = append(out, interval{start: start, end: current.end})
		}
	}
	return out
}

func unionDuration(intervals []interval) int64 {
	var total int64
	for _, in := range mergeIntervals(intervals) {
		total += in.end.Sub(in.start).Milliseconds()
	}
	return total
}
