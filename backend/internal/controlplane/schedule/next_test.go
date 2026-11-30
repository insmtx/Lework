package schedule_test

import (
	"testing"
	"time"

	"github.com/insmtx/lework/backend/internal/controlplane/schedule"
	"github.com/insmtx/lework/backend/internal/controlplane/store"
)

func TestNextOccurrenceDaily(t *testing.T) {
	loc, _ := time.LoadLocation("Asia/Shanghai")
	after := time.Date(2026, 11, 30, 20, 0, 0, 0, loc)
	got, err := schedule.NextOccurrence(store.Schedule{Cadence: store.ScheduleCadenceDaily, Timezone: "Asia/Shanghai", Hour: 21, Minute: 0}, after.UTC())
	if err != nil {
		t.Fatalf("next: %v", err)
	}
	want := time.Date(2026, 11, 30, 21, 0, 0, 0, loc).UTC()
	if !got.Equal(want) {
		t.Fatalf("got %s, want %s", got, want)
	}
}

func TestNextOccurrenceWeekly(t *testing.T) {
	loc, _ := time.LoadLocation("Asia/Shanghai")
	// 2026-11-30 是周一；周一/周三 21:00，周一 22:00 之后应是周三。
	after := time.Date(2026, 11, 30, 22, 0, 0, 0, loc)
	got, err := schedule.NextOccurrence(store.Schedule{Cadence: store.ScheduleCadenceWeekly, DaysOfWeek: []int{1, 3}, Timezone: "Asia/Shanghai", Hour: 21}, after.UTC())
	if err != nil {
		t.Fatalf("next: %v", err)
	}
	if got.In(loc).Weekday() != time.Wednesday {
		t.Fatalf("weekday = %s, want Wednesday", got.In(loc).Weekday())
	}
}

func TestNextOccurrenceCrossesMidnight(t *testing.T) {
	loc, _ := time.LoadLocation("Asia/Shanghai")
	after := time.Date(2026, 11, 30, 23, 30, 0, 0, loc)
	got, err := schedule.NextOccurrence(store.Schedule{Cadence: store.ScheduleCadenceDaily, Timezone: "Asia/Shanghai", Hour: 0, Minute: 15}, after.UTC())
	if err != nil {
		t.Fatalf("next: %v", err)
	}
	want := time.Date(2026, 12, 1, 0, 15, 0, 0, loc).UTC()
	if !got.Equal(want) {
		t.Fatalf("got %s, want %s", got, want)
	}
}

func TestNextOccurrenceRejectsBadSchedule(t *testing.T) {
	_, err := schedule.NextOccurrence(store.Schedule{Cadence: "monthly", Timezone: "Asia/Shanghai", Hour: 1}, time.Now())
	if err == nil {
		t.Fatal("want error for unsupported cadence")
	}
}

func TestNextOccurrenceAtExactTimeGoesToNextDay(t *testing.T) {
	loc, _ := time.LoadLocation("Asia/Shanghai")
	after := time.Date(2026, 11, 30, 21, 0, 0, 0, loc)
	got, err := schedule.NextOccurrence(store.Schedule{Cadence: store.ScheduleCadenceDaily, Timezone: "Asia/Shanghai", Hour: 21}, after.UTC())
	if err != nil {
		t.Fatalf("next: %v", err)
	}
	want := time.Date(2026, 12, 1, 21, 0, 0, 0, loc).UTC()
	if !got.Equal(want) {
		t.Fatalf("got %s, want %s", got, want)
	}
	if got.Location() != time.UTC {
		t.Fatalf("location = %s, want UTC", got.Location())
	}
}

func TestNextOccurrenceDailyIgnoresDaysOfWeek(t *testing.T) {
	loc, _ := time.LoadLocation("Asia/Shanghai")
	after := time.Date(2026, 11, 30, 20, 0, 0, 0, loc) // 周一
	got, err := schedule.NextOccurrence(store.Schedule{
		Cadence:    store.ScheduleCadenceDaily,
		DaysOfWeek: []int{3},
		Timezone:   "Asia/Shanghai",
		Hour:       21,
	}, after.UTC())
	if err != nil {
		t.Fatalf("next: %v", err)
	}
	want := time.Date(2026, 11, 30, 21, 0, 0, 0, loc).UTC()
	if !got.Equal(want) {
		t.Fatalf("got %s, want %s", got, want)
	}
}

func TestNextOccurrenceWeeklySameDayWithDuplicateDays(t *testing.T) {
	loc, _ := time.LoadLocation("Asia/Shanghai")
	after := time.Date(2026, 11, 30, 20, 0, 0, 0, loc) // 周一
	got, err := schedule.NextOccurrence(store.Schedule{
		Cadence:    store.ScheduleCadenceWeekly,
		DaysOfWeek: []int{1, 1, 3},
		Timezone:   "Asia/Shanghai",
		Hour:       21,
	}, after.UTC())
	if err != nil {
		t.Fatalf("next: %v", err)
	}
	want := time.Date(2026, 11, 30, 21, 0, 0, 0, loc).UTC()
	if !got.Equal(want) {
		t.Fatalf("got %s, want %s", got, want)
	}
}

func TestNextOccurrenceWeeklyWrapsToNextWeek(t *testing.T) {
	loc, _ := time.LoadLocation("Asia/Shanghai")
	after := time.Date(2026, 11, 30, 22, 0, 0, 0, loc) // 周一 22:00
	got, err := schedule.NextOccurrence(store.Schedule{
		Cadence:    store.ScheduleCadenceWeekly,
		DaysOfWeek: []int{1},
		Timezone:   "Asia/Shanghai",
		Hour:       21,
	}, after.UTC())
	if err != nil {
		t.Fatalf("next: %v", err)
	}
	want := time.Date(2026, 12, 7, 21, 0, 0, 0, loc).UTC()
	if !got.Equal(want) {
		t.Fatalf("got %s, want %s", got, want)
	}
}

func TestNextOccurrenceRejectsBadDaysOfWeek(t *testing.T) {
	cases := map[string][]int{
		"nil":      nil,
		"empty":    {},
		"too big":  {7},
		"negative": {-1, 1},
	}
	for name, days := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := schedule.NextOccurrence(store.Schedule{
				Cadence:    store.ScheduleCadenceWeekly,
				DaysOfWeek: days,
				Timezone:   "Asia/Shanghai",
				Hour:       21,
			}, time.Now())
			if err == nil {
				t.Fatalf("want error for days_of_week %v", days)
			}
		})
	}
}

func TestNextOccurrenceRejectsBadTimezone(t *testing.T) {
	for _, tz := range []string{"", "Mars/Olympus"} {
		_, err := schedule.NextOccurrence(store.Schedule{
			Cadence:  store.ScheduleCadenceDaily,
			Timezone: tz,
			Hour:     21,
		}, time.Now())
		if err == nil {
			t.Fatalf("want error for timezone %q", tz)
		}
	}
}
