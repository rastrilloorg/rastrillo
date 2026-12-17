package seed

import "testing"

// A change to the stream redraws every app's mark and stage backdrop.
func TestStreamIsPinned(t *testing.T) {
	rng := New("fichas")
	for index, want := range []uint64{0xedef912869a389f7,
		0xb5a883461a30299b, 0xe097e66d7bd96cfe} {
		if got := rng.Next(); got != want {
			t.Errorf("draw %d = %#x, want %#x", index, got, want)
		}
	}
}

func TestBetweenCoversItsRangeAndNoMore(t *testing.T) {
	rng := New("fichas")
	seen := map[int]bool{}
	for range 200 {
		value := rng.Between(-1, 2)
		if value < -1 || value > 2 {
			t.Fatalf("Between(-1, 2) = %d", value)
		}
		seen[value] = true
	}
	if len(seen) != 4 {
		t.Errorf("saw %v, want all of -1 to 2", seen)
	}
}
