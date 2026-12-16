package schedtest

import "testing"

// TestVisitedCollisions forces a cluster of identical hashes across the table
// boundary and checks full state equality.
func TestVisitedCollisions(t *testing.T) {
	for _, hint := range []int{0, 5, 500} {
		var v visited
		v.reserve(hint, 3)
		ids := []uint32{0, 42, 0}
		for i := range 500 {
			ids[0] = uint32(i)
			// Start at the end of the table and wrap around. All
			// rows deliberately share the same hash.
			if v.known(^uint64(0), ids) || !v.known(^uint64(0), ids) {
				t.Fatal(hint, i)
			}
		}
		for i := range 500 {
			ids[0] = uint32(i)
			if !v.known(^uint64(0), ids) {
				t.Fatal("lost row after resize", hint, i)
			}
		}
		if v.count != 500 {
			t.Fatal(v.count)
		}
	}
}

// TestVisitedEmptyState checks that an empty key occupies one entry across
// repeated visits.
func TestVisitedEmptyState(t *testing.T) {
	var v visited
	v.reserve(0, 0)
	if v.known(0, nil) || !v.known(0, nil) || v.count != 1 {
		t.Fatal(v)
	}
}

// TestDictionaryIDs checks that interning a value again returns its original
// ID.
func TestDictionaryIDs(t *testing.T) {
	var d dictionary[int]
	for i := range 100 {
		for j := range i + 1 {
			if id := d.intern(j); int(id) != j || d.values[id] != j {
				t.Fatal(i, j, id)
			}
		}
	}
}
