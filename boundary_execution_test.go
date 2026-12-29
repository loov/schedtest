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
	if m.compiledSource() != nil || m.execution.reference() || m.execution.specialized() {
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
