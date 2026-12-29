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

// TestVisitedWidth checks that the table refuses rows of a different width
// and use before reserve, which would compare across row boundaries.
func TestVisitedWidth(t *testing.T) {
	for _, tc := range []struct {
		name    string
		reserve bool
		ids     []uint32
	}{
		{"short", true, []uint32{1}},
		{"long", true, []uint32{1, 2, 3}},
		{"unreserved", false, []uint32{1, 2}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var v visited
			if tc.reserve {
				v.reserve(0, 2)
				v.known(0, []uint32{1, 2})
			}
			defer func() {
				if recover() == nil {
					t.Fatal("accepted a row of the wrong width")
				}
			}()
			v.known(0, tc.ids)
		})
	}
}

// Returning a table must preserve its capacity but none of its keys.
// Rebinding a machine can change both the width and the initial hint.
func TestVisitedReuse(t *testing.T) {
	var scratch searchScratch[int]
	for _, width := range []int{2, 0, 3, 1} {
		v := scratch.takeCompact()
		v.reserve(0, width)
		ids := make([]uint32, width)
		for i := range 50 {
			if width > 0 {
				ids[width-1] = uint32(i)
			}
			if v.known(15, ids) != (width == 0 && i > 0) || !v.known(15, ids) {
				t.Fatalf("width %d, row %d", width, i)
			}
		}
		scratch.putCompact(v)
		next := scratch.takeCompact()
		next.reserve(0, width)
		if &next.slots[0] != &v.slots[0] || &next.rows[:1][0] != &v.rows[0] {
			t.Fatal("lost table capacity")
		}
		if next.count != 0 || next.known(15, ids) {
			t.Fatal("reused a previous key")
		}
		scratch.putCompact(next)
	}
	v := scratch.takeCompact()
	v.reserve(1<<15, 8)
	scratch.putCompact(v)
	if got := scratch.takeCompact(); got.rows != nil || got.slots != nil {
		t.Fatal("kept oversized table")
	}
}

func TestSnapshotTableCollisions(t *testing.T) {
	var scratch searchScratch[string]
	table := scratch.takeCopies(3)
	check := func(key string, known, fits bool) {
		t.Helper()
		// All rows start at the last slot and wrap to the first.
		if k, f := table.claim(^uint64(0), key); k != known || f != fits {
			t.Fatalf("claim(%q) = %v, %v, want %v, %v", key, k, f, known, fits)
		}
	}
	for _, key := range []string{"a", "b", "c"} {
		check(key, false, true)
	}
	check("d", false, false)
	for _, key := range []string{"a", "b", "c"} {
		check(key, true, true)
	}
	scratch.putCopies(&traversal[string]{copies: table})
	if got := scratch.takeCopies(0); got != table {
		t.Fatal("lost table")
	}
	for _, key := range table.keys[:cap(table.keys)] {
		if key != "" {
			t.Fatal("retained a string after the search")
		}
	}
	check("a", false, true)
	if scratch.takeCopies(maxScratchBytes) != nil {
		t.Fatal("allocated oversized table")
	}
}

// Start at the last slot and wrap through zero. A zero hash also
// shares its fingerprint with one. Cross page and resize boundaries
// and verify both directions of the mapping after growth.
func TestWideSnapshotCollisions(t *testing.T) {
	type state [24]uint64
	table := newSnapshotPages[state]()
	table.pageSize = 3
	hashes := [...]uint32{^uint32(0), 0, 1}
	for i := range 500 {
		key := state{23: uint64(i)}
		id, known, fits := table.claim(hashes[i%3], key)
		if id != ModelState(i) || known || !fits {
			t.Fatal(i, id, known, fits)
		}
	}
	for i := 499; i >= 0; i-- {
		key := state{23: uint64(i)}
		id, known, fits := table.claim(hashes[i%3], key)
		if id != ModelState(i) || !known || !fits || *table.at(id) != key {
			t.Fatal(i, id, known, fits)
		}
	}
	if table.count != 500 {
		t.Fatal(table.count)
	}
}

func TestWideSnapshotPages(t *testing.T) {
	var small searchScratch[[128]byte]
	if small.takeCopies(0) != nil {
		t.Fatal("inline key allocated a table")
	}
	type state [129]byte
	var wide searchScratch[state]
	for _, hint := range []int{0, maxScratchBytes} {
		table := wide.takeCopies(hint)
		if table == nil || table.pages == nil {
			t.Fatal("missing pages", hint)
		}
		// The upper bits differ but the fingerprints coincide.
		for i := range 250 {
			key := state{128: byte(i)}
			if known, fits := table.claim(uint64(i)<<32, key); known || !fits {
				t.Fatal(i)
			}
			if known, fits := table.claim(uint64(i)<<32, key); !known || !fits {
				t.Fatal(i)
			}
		}
		if table.count() != 250 {
			t.Fatal(table.count())
		}
		wide.putCopies(&traversal[state]{copies: table})
		if wide.copies != nil || wide.previous != 250 {
			t.Fatal("retained pages", hint)
		}
	}
	// A key larger than the page budget still gets its own slot.
	var large searchScratch[[16385]byte]
	table := large.takeCopies(0)
	for i := range 3 {
		key := [16385]byte{16384: byte(i)}
		if known, fits := table.claim(0, key); known || !fits {
			t.Fatal(i)
		}
		if *table.pages.at(ModelState(i)) != key {
			t.Fatal("changed key", i)
		}
	}
}
