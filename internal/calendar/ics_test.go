package calendar

import (
	"strings"
	"testing"
	"time"
)

func TestParseICSAndExpand(t *testing.T) {
	sample := strings.Join([]string{
		"BEGIN:VCALENDAR",
		"VERSION:2.0",
		"BEGIN:VEVENT",
		"UID:evt-1@icloud.com",
		"DTSTART;VALUE=DATE:20260601",
		"DTEND;VALUE=DATE:20260602",
		"SUMMARY:Summer Camp\\, Day 1",
		"LOCATION:City Park",
		"BEGIN:VALARM",
		"SUMMARY:Ignore Alarm Summary",
		"END:VALARM",
		"END:VEVENT",
		"BEGIN:VEVENT",
		"UID:evt-2@google.com",
		"DTSTART:20260601T140000Z",
		"DTEND:20260601T150000Z",
		"RRULE:FREQ=WEEKLY;COUNT=3",
		"SUMMARY:Soccer ",
		" Practice",
		"END:VEVENT",
		"END:VCALENDAR",
	}, "\r\n")

	events, err := ParseICS(strings.NewReader(sample))
	if err != nil {
		t.Fatalf("ParseICS failed: %v", err)
	}
	if len(events) != 2 {
		t.Fatalf("got %d events, want 2", len(events))
	}
	if !events[0].AllDay || events[0].Summary != "Summer Camp, Day 1" {
		t.Fatalf("unexpected first event: %+v", events[0])
	}
	if events[1].Summary != "Soccer Practice" {
		t.Fatalf("expected unfolded summary 'Soccer Practice', got %q", events[1].Summary)
	}

	ev := Event{
		ID:      "1",
		Title:   events[1].Summary,
		StartAt: events[1].StartAt,
		EndAt:   events[1].EndAt,
		RRule:   events[1].RRule,
	}
	rangeStart := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	rangeEnd := time.Date(2026, 6, 30, 0, 0, 0, 0, time.UTC)
	occ := expandRecurringEvent(ev, rangeStart, rangeEnd)
	if len(occ) != 3 {
		t.Fatalf("expected 3 recurring instances, got %d", len(occ))
	}
}
