package location

import "testing"

func TestHaversineAndMatchPlace(t *testing.T) {
	home := SavedPlace{ID: "home", Name: "Home", Icon: "🏠", Lat: 28.5383, Lon: -81.3792, RadiusM: 150}
	school := SavedPlace{ID: "school", Name: "School", Icon: "🏫", Lat: 28.5500, Lon: -81.3900, RadiusM: 200}

	// ~50m from Home
	if got := MatchPlace(28.5387, -81.3792, []SavedPlace{home, school}); got == nil || got.Name != "Home" {
		t.Fatalf("expected Home match, got %+v", got)
	}
	// Far away
	if got := MatchPlace(28.6000, -81.4500, []SavedPlace{home, school}); got != nil {
		t.Fatalf("expected nil match, got %+v", got)
	}
}

func TestParseBusNotification(t *testing.T) {
	candidates := []MemberCandidate{
		{ID: "m1", Name: "George", Aliases: "Bus 14, Georgie"},
		{ID: "m2", Name: "Maya", Aliases: "Bus 22"},
	}

	cases := []struct {
		title      string
		body       string
		wantMember string
		wantStatus string
		wantBus    string
	}{
		{"Where's The Bus", "George got on the bus at 7:42 AM", "George", "boarded", ""},
		{"Where's The Bus", "George exited the bus at 3:18 PM", "George", "exited", ""},
		{"Where's The Bus", "George left the bus at 3:20 PM", "George", "exited", ""},
		{"Where's The Bus", "Bus #14 is 5 minutes away from your stop", "George", "approaching", "Bus 14"},
		{"Bus Alert", "Maya boarded Bus 22 at 7:55 AM", "Maya", "boarded", "Bus 22"},
		{"School District", "Bus 22 is delayed by 10 minutes", "Maya", "delayed", "Bus 22"},
	}

	for _, tc := range cases {
		got := ParseBusNotification(tc.title, tc.body, candidates)
		if got.MemberName != tc.wantMember || got.Status != tc.wantStatus || got.BusLabel != tc.wantBus {
			t.Errorf("ParseBusNotification(%q, %q) = (member=%q, status=%q, bus=%q), want (%q, %q, %q)",
				tc.title, tc.body, got.MemberName, got.Status, got.BusLabel,
				tc.wantMember, tc.wantStatus, tc.wantBus)
		}
	}
}
