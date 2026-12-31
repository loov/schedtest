package visited

import (
	"math"
	"testing"
)

func TestReserveOverflow(t *testing.T) {
	var v Rows
	for _, c := range []struct{ states, width int }{
		{math.MaxInt, 1},       // slot count rounds up past the high bit
		{math.MaxInt / 8, 0},   // bytes for the rounded slot count
		{12, math.MaxInt},      // header plus IDs
		{12, math.MaxInt / 32}, // bytes across all rows
	} {
		if err := v.Reserve(c.states, c.width); err != ErrCapacity {
			t.Errorf("Reserve(%d, %d) = %v", c.states, c.width, err)
		}
	}
}

// TestVisitedCollisions forces a cluster of identical hashes across the table
// boundary and checks full state equality.
func TestVisitedCollisions(t *testing.T) {
	for _, hint := range []int{0, 5, 500} {
		var v Rows
		if err := v.Reserve(hint, 3); err != nil {
			t.Fatal(err)
		}
		ids := []uint32{0, 42, 0}
		for i := range 500 {
			ids[0] = uint32(i)
			// Start at the end of the table and wrap around. All
			// rows deliberately share the same hash.
			if v.Known(^uint64(0), ids) || !v.Known(^uint64(0), ids) {
				t.Fatal(hint, i)
			}
		}
		for i := range 500 {
			ids[0] = uint32(i)
			if !v.Known(^uint64(0), ids) {
				t.Fatal("lost row after resize", hint, i)
			}
		}
		if v.Count() != 500 {
			t.Fatal(v.Count())
		}
	}
}

// TestVisitedEmptyState checks that an empty key occupies one entry across
// repeated visits.
func TestVisitedEmptyState(t *testing.T) {
	var v Rows
	if err := v.Reserve(0, 0); err != nil {
		t.Fatal(err)
	}
	if v.Known(0, nil) || !v.Known(0, nil) || v.Count() != 1 {
		t.Fatal(v)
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
			var v Rows
			if tc.reserve {
				if err := v.Reserve(0, 2); err != nil {
					t.Fatal(err)
				}
				v.Known(0, []uint32{1, 2})
			}
			defer func() {
				if recover() == nil {
					t.Fatal("accepted a row of the wrong width")
				}
			}()
			v.Known(0, tc.ids)
		})
	}
}

// Returning a table must preserve its capacity but none of its keys.
// Rebinding a machine can change both the width and the initial hint.
func TestVisitedReuse(t *testing.T) {
	var scratch Scratch[int]
	for _, width := range []int{2, 0, 3, 1} {
		v := scratch.TakeCompact()
		if err := v.Reserve(0, width); err != nil {
			t.Fatal(err)
		}
		ids := make([]uint32, width)
		for i := range 50 {
			if width > 0 {
				ids[width-1] = uint32(i)
			}
			if v.Known(15, ids) != (width == 0 && i > 0) || !v.Known(15, ids) {
				t.Fatalf("width %d, row %d", width, i)
			}
		}
		scratch.PutCompact(v)
		next := scratch.TakeCompact()
		if err := next.Reserve(0, width); err != nil {
			t.Fatal(err)
		}
		if &next.slots[0] != &v.slots[0] || &next.rows[:1][0] != &v.rows[0] {
			t.Fatal("lost table capacity")
		}
		if next.Count() != 0 || next.Known(15, ids) {
			t.Fatal("reused a previous key")
		}
		scratch.PutCompact(next)
	}
	v := scratch.TakeCompact()
	if err := v.Reserve(1<<15, 8); err != nil {
		t.Fatal(err)
	}
	scratch.PutCompact(v)
	if got := scratch.TakeCompact(); got.rows != nil || got.slots != nil {
		t.Fatal("kept oversized table")
	}
}

func TestSnapshotTableCollisions(t *testing.T) {
	var scratch Scratch[string]
	table := scratch.takeTable(3)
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
	scratch.PutCopies(&Copies[string]{table: table})
	if got := scratch.takeTable(0); got != table {
		t.Fatal("lost table")
	}
	for _, key := range table.keys[:cap(table.keys)] {
		if key != "" {
			t.Fatal("retained a string after the search")
		}
	}
	check("a", false, true)
	if scratch.takeTable(maxScratchBytes) != nil {
		t.Fatal("allocated oversized table")
	}
}

// Start at the last slot and wrap through zero. A zero hash also
// shares its fingerprint with one. Cross page and resize boundaries
// and verify both directions of the mapping after growth.
func TestWideSnapshotCollisions(t *testing.T) {
	type state [24]uint64
	table := NewPages[state]()
	table.pageSize = 3
	hashes := [...]uint32{^uint32(0), 0, 1}
	for i := range 500 {
		key := state{23: uint64(i)}
		id, known, fits := table.Claim(hashes[i%3], key)
		if id != uint32(i) || known || !fits {
			t.Fatal(i, id, known, fits)
		}
	}
	for i := 499; i >= 0; i-- {
		key := state{23: uint64(i)}
		id, known, fits := table.Claim(hashes[i%3], key)
		if id != uint32(i) || !known || !fits || *table.At(id) != key {
			t.Fatal(i, id, known, fits)
		}
	}
	if table.Count() != 500 {
		t.Fatal(table.Count())
	}
}

func TestWideSnapshotPages(t *testing.T) {
	var small Scratch[[128]byte]
	if small.takeTable(0) != nil {
		t.Fatal("inline key allocated a table")
	}
	type state [129]byte
	var wide Scratch[state]
	for _, hint := range []int{0, maxScratchBytes} {
		table := wide.takeTable(hint)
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
		wide.PutCopies(&Copies[state]{table: table})
		if wide.copies != nil || wide.previous != 250 {
			t.Fatal("retained pages", hint)
		}
	}
	// A key larger than the page budget still gets its own slot.
	var large Scratch[[16385]byte]
	table := large.takeTable(0)
	for i := range 3 {
		key := [16385]byte{16384: byte(i)}
		if known, fits := table.claim(0, key); known || !fits {
			t.Fatal(i)
		}
		if *table.pages.At(uint32(i)) != key {
			t.Fatal("changed key", i)
		}
	}
}

// A small reservation can split one search between the table and a map.
// Neither store may retain a caller's mutable key or leak into the next run.
func TestCopiesOverflow(t *testing.T) {
	type key [256]byte
	var scratch Scratch[key]
	for run, hint := range []int{2, 0} {
		copies := scratch.TakeCopies(hint)
		var k key
		for pass := range 2 {
			for i := range 5 {
				k[255] = byte(i)
				if copies.Known(&k) != (pass > 0) {
					t.Fatalf("hint %d, pass %d, key %d", hint, pass, i)
				}
			}
			if copies.Count() != 5 {
				t.Fatalf("hint %d, pass %d, count %d", hint, pass, copies.Count())
			}
		}
		scratch.PutCopies(&copies)
		if held := scratch.Retained(); held.Previous != 5 || held.Keys != []int{2, 5}[run] {
			t.Fatalf("hint %d retained %+v", hint, held)
		}
	}
}
