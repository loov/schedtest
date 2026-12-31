package counter

import (
	"reflect"
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/native"
)

type machine = schedtest.Compiled

func compile(t testing.TB, setup func(*schedtest.Scenario)) machine {
	t.Helper()
	m, err := schedtest.Compile(setup)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func predicate(t *testing.T, m machine, name string) func(schedtest.ModelState) bool {
	t.Helper()
	holds, ok := schedtest.LookupPredicate(m, name)
	if !ok {
		t.Fatal("missing predicate", name)
	}
	return holds
}

func recount(s *schedtest.Scenario) {
	var w Stock
	s.Go("recount", func(a *schedtest.Actor) { Recount(a, &w) })
	s.Predicate("one", func() bool { return w.OnHand == 1 })
}

// TestResume checks that the chosen count survives inspection and a
// write through one continuation leaves the other snapshots unchanged.
func TestResume(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		m := compile(t, recount)
		one := predicate(t, m, "one")
		step := func(id schedtest.ModelState, label string, n, choice int) schedtest.ModelState {
			t.Helper()
			if got, count := m.Offer(id, 0); got != label || count != n {
				t.Fatalf("got %q/%d, want %q/%d", got, count, label, n)
			}
			return m.Resume(id, schedtest.Choice{Label: label, Variant: choice})
		}
		start := step(m.Initial, "recount", 1, 0)
		zero := step(start, "count", 2, 0)
		next := step(start, "count", 2, 1)
		saved := step(next, "inspect", 1, 0)
		if !one(saved) || one(next) || one(step(zero, "inspect", 1, 0)) || step(next, "inspect", 1, 0) != saved {
			t.Fatal("recount wrote before inspection or lost its saved value")
		}
		if _, n := m.Offer(saved, 0); n != 0 {
			t.Fatal("completed recount can still run")
		}
	})
}

// TestBothSearches compares the complete schedules of the Go actors
// with the compiled search. Two sets of four steps interleave 70 ways.
func TestBothSearches(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		var nativePaths, compiled [][]schedtest.Choice
		replay := native.Check(t, Returns, schedtest.Options{Exhaustive: true, Trace: func(p []schedtest.Choice) { nativePaths = append(nativePaths, p) }})
		m := compile(t, Returns)
		lost := predicate(t, m, "lost return")
		both := predicate(t, m, "both recorded")
		var outcomes [2]bool
		terminal := m.Terminal
		m.Terminal = func(id schedtest.ModelState) error {
			if terminal != nil {
				if err := terminal(id); err != nil {
					return err
				}
			}

			outcomes[0] = outcomes[0] || lost(id)
			outcomes[1] = outcomes[1] || both(id)
			return nil
		}
		copied := m.Search(t, schedtest.Options{Exhaustive: true, Trace: func(p []schedtest.Choice) { compiled = append(compiled, p) }})
		if len(nativePaths) != 70 || !reflect.DeepEqual(nativePaths, compiled) || copied.Steps >= replay.Steps || outcomes != [2]bool{true, true} {
			t.Fatal(replay, copied, outcomes, len(nativePaths), len(compiled))
		}
		want := m.Search(t, schedtest.Options{})
		if got := m.Search(t, schedtest.Options{Compact: true, Audit: true}); got != want {
			t.Fatal(got, want)
		}
	})
}

func BenchmarkResume(b *testing.B) {
	schedtest.RunBenchmark(b, func(b *testing.B) {
		m := compile(b, Returns)
		b.ReportAllocs()
		for b.Loop() {
			m.Search(b, schedtest.Options{})
		}
	})
}

// TestNativeEquivalence compares the stock after every step on every
// interleaving of a recount with a return, for both shelf counts.
func TestNativeEquivalence(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		type observation struct {
			path   []schedtest.Choice
			values []Stock
		}
		var nativeObservations, compiled []observation
		var values []Stock
		native.Check(t, func(s *schedtest.Scenario) {
			var w Stock
			values = nil
			s.Go("recount", func(a *schedtest.Actor) { Recount(a, &w) })
			s.Go("return", func(a *schedtest.Actor) { ReturnItem(a, &w) })
			s.Check = func() error { values = append(values, w); return nil }
		}, schedtest.Options{Exhaustive: true, Trace: func(path []schedtest.Choice) {
			nativeObservations = append(nativeObservations, observation{path, values})
		}})
		m := compile(t, func(s *schedtest.Scenario) {
			var w Stock
			s.Go("recount", func(a *schedtest.Actor) { Recount(a, &w) })
			s.Go("return", func(a *schedtest.Actor) { ReturnItem(a, &w) })
			s.Invariant(func() bool { return w.OnHand >= 0 && w.OnHand <= 2 && w.Returns >= 0 && w.Returns <= 1 })
			s.Predicate("one", func() bool { return w.OnHand == 1 })
			s.Predicate("two", func() bool { return w.OnHand == 2 })
			s.Predicate("returned", func() bool { return w.Returns == 1 })
		})
		one, two, returned := predicate(t, m, "one"), predicate(t, m, "two"), predicate(t, m, "returned")
		m.Search(t, schedtest.Options{Exhaustive: true, Trace: func(path []schedtest.Choice) {
			id := m.Initial
			var values []Stock
			for _, c := range path {
				id = m.Resume(id, c)
				var w Stock
				if one(id) {
					w.OnHand = 1
				} else if two(id) {
					w.OnHand = 2
				}
				if returned(id) {
					w.Returns = 1
				}
				values = append(values, w)
			}
			compiled = append(compiled, observation{path, values})
		}})
		if len(nativeObservations) != 70 || len(nativeObservations) != len(compiled) {
			t.Fatal(len(nativeObservations), len(compiled))
		}
		for i, want := range nativeObservations {
			if !reflect.DeepEqual(want, compiled[i]) {
				t.Fatalf("native %v, compiled %v", want, compiled[i])
			}
		}
	})
}

// TestCanceledRecount stops after choosing one item but before inspection.
func TestCanceledRecount(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		var w Stock
		opts := schedtest.Options{Schedule: "0,0.1"}
		native.Check(t, func(s *schedtest.Scenario) {
			s.Go("recount", func(a *schedtest.Actor) { Recount(a, &w) })
		}, opts)
		if w.OnHand != 0 {
			t.Fatal(w)
		}
		m := compile(t, recount)
		one := predicate(t, m, "one")
		check := m.Check
		m.Check = func(id schedtest.ModelState) error {
			if err := check(id); err != nil {
				return err
			}
			if one(id) {
				return schedtest.Violation("early write")
			}
			return nil
		}
		if stats := m.Search(t, opts); stats.Complete || stats.Steps != 2 {
			t.Fatal(stats)
		}
	})
}
