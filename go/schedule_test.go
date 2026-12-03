package main

import (
	"testing"
	"time"
)

func TestNextScheduledRunAcrossClockChanges(t *testing.T) {
	const layout = time.RFC3339
	cfg := pluginConfig{
		Timezone:  "Europe/Berlin",
		Schedules: []schedule{{ID: "early", At: "02:30"}},
	}
	for _, tc := range []struct {
		name string
		now  string
		want string
	}{
		{"before spring gap", "2026-03-28T12:00:00+01:00", "2026-03-30T02:30:00+02:00"},
		{"during spring gap day", "2026-03-29T12:00:00+02:00", "2026-03-30T02:30:00+02:00"},
		{"before autumn repeat", "2026-10-24T12:00:00+02:00", "2026-10-25T02:30:00+01:00"},
		{"after autumn run", "2026-10-25T02:40:01+01:00", "2026-10-26T02:30:00+01:00"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now, err := time.Parse(layout, tc.now)
			if err != nil {
				t.Fatal(err)
			}
			next, ok := nextScheduledRun(cfg, now)
			if !ok || next.BaseTime.Format(layout) != tc.want {
				t.Fatalf("next configured time = %v (found: %t), want %s", next.BaseTime, ok, tc.want)
			}
		})
	}
}

func TestLatestDueSchedule(t *testing.T) {
	cfg := pluginConfig{
		Timezone: "UTC",
		Schedules: []schedule{
			{ID: "morning", At: "06:00"},
			{ID: "afternoon", At: "12:00"},
		},
	}
	planned := time.Date(2026, time.November, 29, 6, 0, 0, 0, time.UTC)
	pending, ok := nextScheduledRun(cfg, planned.Add(-time.Nanosecond))
	if !ok {
		t.Fatal("expected initial schedule")
	}
	for _, tc := range []struct {
		now  time.Time
		want time.Time
	}{
		{planned.Add(23 * time.Minute), planned},
		{planned.Add(7 * time.Hour), planned.Add(6 * time.Hour)},
		{planned.Add(9*24*time.Hour + time.Hour), planned.Add(9 * 24 * time.Hour)},
	} {
		got := latestDueSchedule(cfg, pending, tc.now)
		if !got.BaseTime.Equal(tc.want) {
			t.Errorf("latest due at %v has configured time %v, want %v", tc.now, got.BaseTime, tc.want)
		}
	}
}

func TestScheduleDelayIsBoundedAndStable(t *testing.T) {
	cfg := pluginConfig{Timezone: "UTC", Schedules: []schedule{{ID: "night", At: "23:59"}}}
	start := time.Date(2026, time.December, 1, 23, 59, 0, 0, time.UTC)
	delays := make(map[time.Duration]bool)
	for day := 0; day < 30; day++ {
		base := start.AddDate(0, 0, day)
		next, ok := nextScheduledRun(cfg, base)
		if !ok || !next.BaseTime.Equal(base) {
			t.Fatalf("expected the occurrence for %v, got %+v", base, next)
		}
		delay := next.Time.Sub(base)
		if delay < time.Minute || delay > 10*time.Minute {
			t.Fatalf("delay outside the requested range: %v", delay)
		}
		delays[delay] = true
		for _, saved := range []time.Time{base, next.Time} {
			restored, ok := restoreScheduledRun(cfg, saved)
			if !ok || !restored.Time.Equal(next.Time) {
				t.Errorf("restoring %v gave %v, want %v", saved, restored.Time, next.Time)
			}
		}
		stillPending, ok := nextScheduledRun(cfg, next.Time.Add(-time.Nanosecond))
		if !ok || !stillPending.Time.Equal(next.Time) {
			t.Errorf("pending occurrence moved across midnight: from %v to %v", next.Time, stillPending.Time)
		}
	}
	if len(delays) < 2 {
		t.Fatal("expected delays to vary between occurrences")
	}
}

func TestLateScheduledRunIsAttempted(t *testing.T) {
	w := newWarmer()
	w.config.Enabled = true
	planned := time.Date(2026, time.November, 29, 5, 0, 0, 0, time.UTC)
	w.runScheduled(scheduledRun{ID: "morning", At: "06:00", BaseTime: planned, Time: planned.Add(5 * time.Minute)}, planned.Add(23*time.Minute))

	logs := w.Logs()
	if len(logs) < 3 || logs[0].Event != "schedule.caught_up" ||
		logs[0].Fields["configured_at"] != planned.Format(time.RFC3339) ||
		logs[0].Fields["scheduled_at"] != planned.Add(5*time.Minute).Format(time.RFC3339) || logs[2].Event != "warmup.started" {
		t.Fatalf("expected a catch-up attempt, got %+v", logs)
	}
	if status := w.Status(); status.LastRun == nil || status.LastSource != "schedule:morning" {
		t.Fatalf("expected the late run to be recorded: %+v", status)
	}
}
