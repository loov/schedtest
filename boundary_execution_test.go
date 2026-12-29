//go:build schedtest_ssa

package schedtest

import (
	"testing"
	"unsafe"
)

func TestCompiledExecutionSize(t *testing.T) {
	var m Machine[ModelState]
	if n := unsafe.Sizeof(m.execution); n > unsafe.Sizeof(&m) {
		t.Fatalf("compiled metadata occupies %d bytes in every machine copy", n)
	}
	// On 64-bit Go the heap header for this pointer-bearing object
	// needs a word in the same 1024-byte allocation.
	if word := unsafe.Sizeof(&m); word == 8 {
		if n := unsafe.Sizeof(traversal[ModelState]{}); n+word > 1024 {
			t.Fatalf("a %d-byte traversal exceeds the 1024-byte class with its header", n)
		}
	}
}

func TestCompiledBindingCopies(t *testing.T) {
	var m Machine[ModelState]
	if m.unmodifiedTypedMachine() != nil || m.execution.reference() || m.execution.specialized() {
		t.Fatal("empty machine has compiled configuration")
	}
	BindSSAPredicate(&m, "ready", func(id ModelState) bool { return id == 1 }, false)
	BindSSALabels(&m, []string{"old"})
	BindSSAChoices(&m, func(ModelState, int) []string { return []string{"a"} })
	other := m
	BindSSALabels(&other, []string{"new"})
	BindSSAChoices(&other, func(ModelState, int) []string { return []string{"b"} })
	BindSSAPredicate(&other, "new", func(ModelState) bool { return true }, false)
	if _, ok := LookupPredicate(m, "new"); ok {
		t.Fatal("added predicate to the original machine")
	}
	for i, machine := range []Machine[ModelState]{m, other} {
		test, ok := LookupPredicate(machine, "ready")
		if !ok || !test(1) || test(0) {
			t.Fatal("lost predicate", i)
		}
		b := machine.execution.script()
		if b.labels[0] != []string{"old", "new"}[i] || b.options(0, 0)[0] != []string{"a", "b"}[i] {
			t.Fatal("wrong script bindings", i, b.labels, b.options(0, 0))
		}
	}
}

// Copies of a compiled machine share the workspace. A callback can start
// a nested search before the outer one has finished using the table.
func TestCompiledJournalReuse(t *testing.T) {
	m := comparisonMachine()
	BindSSALabels(&m, []string{"write"})
	want, err := m.Explore(Options{})
	if err != nil || !want.Complete || want.States != 2 {
		t.Fatal(want, err)
	}
	search := func(t *testing.T, run Machine[comparisonState], opts Options) {
		t.Helper()
		got, err := run.Explore(opts)
		if err != nil || got != want {
			t.Fatal(got, err)
		}
	}
	opts := Options{Compact: true, Audit: true}
	search(t, m, opts)
	cache := m.execution.scratch()
	if len(cache.compact.slots) == 0 {
		t.Fatal("missing compact workspace")
	}
	partial, err := m.Explore(Options{Compact: true, MaxRuns: 1})
	if err != nil || partial.Complete {
		t.Fatal(partial, err)
	}
	nested := m
	nested.Check = func(comparisonState) error {
		search(t, m, opts)
		return nil
	}
	search(t, nested, opts)
	for i := range 4 {
		t.Run("concurrent", func(t *testing.T) {
			t.Parallel()
			for range 25 {
				search(t, m, Options{Compact: true, Audit: true, Rescan: i%2 == 0, ExpectedStates: i * 50})
			}
		})
	}
}

// An earlier run can predict too few states. Revisit both sides of
// the capacity boundary, then repeat with enough room for every key.
func TestCompiledCopyReuse(t *testing.T) {
	type state struct {
		pad          [129]byte
		depth, value int
	}
	m := Machine[state]{
		Actors: 1,
		Offer: func(s state, _ int) (string, int) {
			if s.depth == 3 {
				return "", 0
			}
			return "pick", 4
		},
		Resume: func(s state, c Choice) state {
			s.depth++
			s.value = c.Variant % 2
			return s
		},
	}
	want, err := m.Explore(Options{})
	if err != nil || !want.Complete || want.States != 6 {
		t.Fatal(want, err)
	}
	all, err := m.Explore(Options{Exhaustive: true})
	if err != nil || all.Runs != 64 {
		t.Fatal(all, err)
	}
	BindSSALabels(&m, []string{"pick"})
	check := func(t *testing.T, run Machine[state], opts Options, expected Stats) {
		t.Helper()
		if got, err := run.Explore(opts); err != nil || got != expected {
			t.Fatalf("%+v: got %v, %v, want %v", opts, got, err, expected)
		}
	}
	// Exercise the paged path on a first search, including exhaustive
	// visits. A size hint would select a flat table from the start.
	for _, exhaustive := range []bool{false, true} {
		fresh := m
		BindSSALabels(&fresh, []string{"pick"})
		expected := want
		if exhaustive {
			expected = all
		}
		check(t, fresh, Options{Exhaustive: exhaustive}, expected)
		scratch := fresh.execution.scratch()
		if scratch.previous != want.States || scratch.copies != nil {
			t.Fatal("unexpected first-search workspace", scratch.previous)
		}
		check(t, fresh, Options{}, want)
		if scratch.copies == nil || cap(scratch.copies.keys) != want.States {
			t.Fatal("did not reuse the previous state count")
		}
	}
	check(t, m, Options{ExpectedStates: 3}, want)
	cache := m.execution.scratch()
	if cache.copies == nil || cap(cache.copies.keys) != 3 || cache.previous != 6 {
		t.Fatal("did not use both the table and overflow map")
	}
	check(t, m, Options{}, want)
	if cap(cache.copies.keys) != 6 {
		t.Fatal("did not resize the table")
	}
	check(t, m, Options{Exhaustive: true}, all)
	nested := m
	nested.Check = func(state) error {
		check(t, m, Options{}, want)
		return nil
	}
	check(t, nested, Options{}, want)
	for range 4 {
		t.Run("concurrent", func(t *testing.T) {
			t.Parallel()
			for range 20 {
				check(t, m, Options{}, want)
			}
		})
	}
}

func TestWideSnapshotIDs(t *testing.T) {
	type state struct {
		values [128]byte
		name   string
	}
	var initial state
	for _, mode := range []ModelMode{ModelOptimized, ModelReference, ModelCompare} {
		load, save, storage := snapshotIDs(initial, mode)
		per := int64(unsafe.Sizeof(initial))
		if mode == ModelOptimized {
			per += 8
		}
		if storage() != per || load(0) != initial {
			t.Fatal(mode, storage(), per)
		}
		s := state{name: "copied"}
		for i := range 200 {
			s.values[127] = byte(i)
			if id := save(s); id != ModelState(i+1) || load(id) != s {
				t.Fatal(mode, i, id)
			}
		}
		for i := range 200 {
			s.values[127] = byte(i)
			prev := ModelState(i + 1)
			if load(prev) != s {
				t.Fatal("changed snapshot", mode, i)
			}
			if id := save(s); (id == prev) != (mode == ModelOptimized) || load(id) != s {
				t.Fatal(mode, i, prev, id)
			}
		}
		n := int64(401)
		if mode == ModelOptimized {
			n = 201
		}
		if storage() != n*per {
			t.Fatal(mode, storage(), n*per)
		}
	}
}

func TestWideSnapshotReaders(t *testing.T) {
	type state [24]uint64
	load, save, storage := snapshotIDs(state{}, ModelOptimized)
	for start := range 4 {
		t.Run("steps", func(t *testing.T) {
			t.Parallel()
			for i := range 256 {
				s := state{0: uint64((start + i) % 256)}
				id := save(s)
				if load(id) != s || save(s) != id || storage() < int64(id+1)*int64(unsafe.Sizeof(s)+8) {
					t.Fatal(i, id)
				}
			}
		})
	}
}
