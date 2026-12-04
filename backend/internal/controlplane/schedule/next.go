// Package schedule 计算项目定时计划的下一次触发时刻。
package schedule

import (
	"fmt"
	"strings"
	"time"

	"github.com/insmtx/lework/backend/internal/controlplane/store"
)

// 扫描窗口：daily 今天不满足则明天必然满足；weekly 最多等一周，取 14 天留余量。
const (
	dailyScanDays  = 2
	weeklyScanDays = 14
)

// NextOccurrence 返回严格晚于 after 的下一次触发时刻，结果统一为 UTC。
//
// 时区由计划自带；这里不兜底默认值，缺省时区由 API 层写入，避免同一份计划在
// 不同调用路径上被解释成不同时区。时刻用 time.Date 在本地时区构造后再转 UTC，
// 因此跨 DST 的墙上时间仍按用户意图解释。
func NextOccurrence(sch store.Schedule, after time.Time) (time.Time, error) {
	if strings.TrimSpace(sch.Timezone) == "" {
		return time.Time{}, fmt.Errorf("schedule timezone: empty")
	}
	loc, err := time.LoadLocation(sch.Timezone)
	if err != nil {
		return time.Time{}, fmt.Errorf("load timezone %q: %w", sch.Timezone, err)
	}

	switch sch.Cadence {
	case store.ScheduleCadenceDaily:
		return nextDaily(sch.Hour, sch.Minute, after, loc)
	case store.ScheduleCadenceWeekly:
		days, err := normalizeDaysOfWeek(sch.DaysOfWeek)
		if err != nil {
			return time.Time{}, err
		}
		return nextWeekly(days, sch.Hour, sch.Minute, after, loc)
	case store.ScheduleCadenceInterval:
		return nextInterval(sch.IntervalMinutes, sch.NextRunAt, after)
	default:
		return time.Time{}, fmt.Errorf("schedule cadence %q: unsupported", sch.Cadence)
	}
}

// nextInterval 以 NextRunAt 为锚点每 minutes 分钟返回下一个时刻。
//
// 锚点在 after 之后时直接用锚点，让「刚改过频率」的计划等到用户指定的时刻；
// 错过多个窗口时按整倍数跳到 after 之后，不补跑中间错过的次数。
func nextInterval(minutes int, anchor *time.Time, after time.Time) (time.Time, error) {
	if minutes <= 0 {
		return time.Time{}, fmt.Errorf("interval cadence: interval_minutes must be positive")
	}
	step := time.Duration(minutes) * time.Minute
	base := after
	if anchor != nil {
		base = *anchor
	}
	if base.After(after) {
		return base.UTC(), nil
	}
	k := after.Sub(base)/step + 1
	return base.Add(k * step).UTC(), nil
}

// nextDaily 从 after 当天开始找第一个 hour:minute。
func nextDaily(hour, minute int, after time.Time, loc *time.Location) (time.Time, error) {
	start := after.In(loc)
	for i := 0; i < dailyScanDays; i++ {
		day := start.AddDate(0, 0, i)
		// DST 跳过的本地时刻由 time.Date 归一化到相邻有效时刻，不会报错。
		candidate := time.Date(day.Year(), day.Month(), day.Day(), hour, minute, 0, 0, loc)
		if candidate.After(after) {
			return candidate.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("next daily occurrence after %s: not found in %d days", after, dailyScanDays)
}

// nextWeekly 从 after 当天开始，在一周内找第一个命中星期且时刻晚于 after 的日子。
func nextWeekly(days map[int]bool, hour, minute int, after time.Time, loc *time.Location) (time.Time, error) {
	start := after.In(loc)
	for i := 0; i < weeklyScanDays; i++ {
		day := start.AddDate(0, 0, i)
		if !days[int(day.Weekday())] {
			continue
		}
		// DST 跳过的本地时刻由 time.Date 归一化到相邻有效时刻，不会报错。
		candidate := time.Date(day.Year(), day.Month(), day.Day(), hour, minute, 0, 0, loc)
		if candidate.After(after) {
			return candidate.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("next weekly occurrence after %s: not found in %d days", after, weeklyScanDays)
}

// normalizeDaysOfWeek 去重并校验 0–6；重复的星期是调用方的输入噪音，不当作错误。
func normalizeDaysOfWeek(days []int) (map[int]bool, error) {
	if len(days) == 0 {
		return nil, fmt.Errorf("schedule days_of_week: empty")
	}
	out := make(map[int]bool, len(days))
	for _, d := range days {
		if d < 0 || d > 6 {
			return nil, fmt.Errorf("schedule days_of_week %v: weekday %d out of range 0-6", days, d)
		}
		out[d] = true
	}
	return out, nil
}
