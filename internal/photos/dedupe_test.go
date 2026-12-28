package photos

import "testing"

func TestDeduplicatePhotos(t *testing.T) {
	in := []Photo{
		{ID: "1", Filename: "a.jpg", ContentHash: "hash-a"},
		{ID: "2", Filename: "b.jpg", ContentHash: "hash-b"},
		{ID: "3", Filename: "a2.jpg", ContentHash: "hash-a"},
		{ID: "4", Filename: "legacy1.jpg", ContentHash: ""},
		{ID: "5", Filename: "legacy2.jpg", ContentHash: ""},
		{ID: "6", Filename: "b2.jpg", ContentHash: "hash-b"},
	}

	got := DeduplicatePhotos(in)
	if len(got) != 4 {
		t.Fatalf("expected 4 unique photos, got %d", len(got))
	}
	wantIDs := []string{"1", "2", "4", "5"}
	for i, want := range wantIDs {
		if got[i].ID != want {
			t.Fatalf("index %d: expected ID %s, got %s", i, want, got[i].ID)
		}
	}
}
