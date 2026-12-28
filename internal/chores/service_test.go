package chores

import (
	"testing"
	"time"
)

func TestMatchesDate(t *testing.T) {
	mon := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC) // Monday (1)
	sat := time.Date(2026, 6, 6, 0, 0, 0, 0, time.UTC) // Saturday (6)

	if !matchesDate(Chore{Recurrence: "weekdays"}, mon.Format("2006-01-02"), int16(mon.Weekday())) {
		t.Fatal("expected weekdays chore to match Monday")
	}
	if matchesDate(Chore{Recurrence: "weekdays"}, sat.Format("2006-01-02"), int16(sat.Weekday())) {
		t.Fatal("expected weekdays chore not to match Saturday")
	}
	if !matchesDate(Chore{Recurrence: "weekends"}, sat.Format("2006-01-02"), int16(sat.Weekday())) {
		t.Fatal("expected weekends chore to match Saturday")
	}
	if !matchesDate(Chore{Recurrence: "once", DueDate: &mon}, "2026-06-01", 1) {
		t.Fatal("expected once chore to match its due date")
	}
	if matchesDate(Chore{Recurrence: "once", DueDate: &mon}, "2026-06-02", 2) {
		t.Fatal("expected once chore not to match different date")
	}
}

func TestPeriodWindowStart(t *testing.T) {
	// Sunday, June 7, 2026 15:30 UTC -> week started Monday, June 1
	sun := time.Date(2026, 6, 7, 15, 30, 0, 0, time.UTC)

	if start, ok := periodWindowStart(sun, "daily"); !ok || start.Format("2006-01-02") != "2026-06-07" {
		t.Fatalf("daily start = %v, %v", start, ok)
	}
	if start, ok := periodWindowStart(sun, "weekly"); !ok || start.Format("2006-01-02") != "2026-06-01" {
		t.Fatalf("weekly start = %v, %v", start, ok)
	}
	if start, ok := periodWindowStart(sun, "monthly"); !ok || start.Format("2006-01-02") != "2026-06-01" {
		t.Fatalf("monthly start = %v, %v", start, ok)
	}
	if start, ok := periodWindowStart(sun, "one_time"); !ok || !start.IsZero() {
		t.Fatalf("one_time start = %v, %v", start, ok)
	}
	if _, ok := periodWindowStart(sun, "unlimited"); ok {
		t.Fatal("expected unlimited to be unbounded")
	}
}
