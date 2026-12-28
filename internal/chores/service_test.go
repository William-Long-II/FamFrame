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
