package boundary

import (
	"errors"
	"os"
	"slices"
	"testing"

	st "github.com/loov/schedtest"
)

func count(s *st.Scenario) {
	var n int
	s.Group("add", 2, func(a *st.Actor) {
		old := n
		a.Step("pause")
		n = old + 1
	})
	s.Invariant(func() bool { return n <= 2 })
}

func TestCounter(t *testing.T) {
	t.Parallel()
	st.Run(t, func(t *testing.T) {
		once(t)
		for range 2 {
			traces := 0
			stats := st.Check(t, count, st.Options{Trace: func([]st.Choice) { traces++ }})
			if !stats.Complete || traces == 0 {
				t.Fatal(stats, traces)
			}
		}
	})
}

func TestInline(t *testing.T) {
	t.Parallel()
	st.Run(t, func(t *testing.T) {
		once(t)
		stats := st.Check(t, func(s *st.Scenario) {
			s.Go("inline", func(a *st.Actor) { a.Step("pause") })
		}, st.Options{Compact: true, Audit: true})
		if stats.Steps != 2 || !stats.Complete {
			t.Fatal(stats)
		}
	})
}

func TestOrdinary(t *testing.T) { once(t) }

func once(t *testing.T) {
	t.Helper()
	if dir := os.Getenv("BOUNDARY_RECORD"); dir != "" {
		f, err := os.OpenFile(dir+"/"+t.Name(), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func scalarMap(s *st.Scenario) {
	m := make(map[int]int)
	s.Go("map", func(*st.Actor) { m[1]++ })
	s.Invariant(func() bool { return m[1] == len(m) })
}

func unsupported(s *st.Scenario) {
	s.Go("builtin", func(*st.Actor) { go println("unsupported") })
}

func TestUnsupported(t *testing.T) {
	if os.Getenv("BOUNDARY_NEGATIVE") == "" {
		t.Skip()
	}
	st.Run(t, func(t *testing.T) { st.Check(t, unsupported, st.Options{}) })
}

func TestGroup(t *testing.T) {
	st.Run(t, func(t *testing.T) {
		for _, name := range []string{"left", "right", "skipped"} {
			t.Run(name, func(t *testing.T) {
				if os.Getenv("BOUNDARY_SELECT") != "" && (name != "left" || !testing.Short()) {
					t.Fatal("unexpected selection", t.Name())
				}
				st.Check(t, count, st.Options{})
			})
		}
	})
}

func TestMain(m *testing.M) {
	if os.Getenv("BOUNDARY_MASK") == "missing" && inChild {
		os.Exit(0)
	}
	code := m.Run()
	if os.Getenv("BOUNDARY_MASK") == "cleanup" && inChild {
		os.Exit(0)
	}
	os.Exit(code)
}

func TestResult(t *testing.T) {
	st.Run(t, func(t *testing.T) {
		switch os.Getenv("BOUNDARY_MASK") {
		case "cleanup":
			t.Cleanup(func() { t.Error("cleanup failure") })
		case "skip":
			t.Skip("intentional skip")
		case "scenario":
			st.Check(t, func(s *st.Scenario) {
				s.Go("panic", func(a *st.Actor) { a.Step("before"); panic("boundary panic") })
			}, st.Options{})
		case "duplicate":
			st.Check(t, first(), st.Options{})
		}
	})
}

// Two literal setup functions with the same source position must
// never silently select the other one's machine.
func first() func(*st.Scenario) {
	a, b := func(s *st.Scenario) { s.Go("a", func(*st.Actor) {}) }, func(s *st.Scenario) { s.Go("b", func(*st.Actor) {}) }
	_ = b
	return a
}

func TestInput(t *testing.T) {
	st.Run(t, func(t *testing.T) {
		if os.Getenv("BOUNDARY_INPUT") == "second" {
			t.Fatal("changed input")
		}
	})
}

func TestCompile(t *testing.T) {
	st.Run(t, func(t *testing.T) {
		m, err := st.Compile(count)
		if err != nil {
			t.Fatal(err)
		}
		var first st.Stats
		for i := range 2 {
			traces := 0
			opts := st.Options{Trace: func([]st.Choice) { traces++ }}
			got, err := m.Explore(opts)
			if err != nil || !got.Complete || traces == 0 || i > 0 && got != first {
				t.Fatal(got, err, traces)
			}
			first = got
		}
		if got, err := m.Explore(st.Options{Compact: true, Audit: true}); err != nil || got != first {
			t.Fatal(got, err)
		}
		label, n := m.Offer(m.Initial, 0)
		if n != 1 {
			t.Fatal(label, n)
		}
		choice := st.Choice{Actor: 0, Label: label}
		next := m.Resume(m.Initial, choice)
		if next == m.Initial || m.Resume(m.Initial, choice) != next {
			t.Fatal("unstable snapshot")
		}
		changed := m
		changed.Check = func(s st.ModelState) error {
			if s == next {
				return st.Violation("observer")
			}
			return nil
		}
		if _, err := changed.Explore(st.Options{}); err == nil {
			t.Fatal("missed observer")
		}
		symmetric := st.Options{Symmetry: true, Verify: true}
		original := m.Search(t, symmetric)
		group := m.Interchangeable(0, 2)
		reduced := group.Search(t, symmetric)
		if got := m.Search(t, symmetric); got != original {
			t.Fatal("group changed the original machine", got, original)
		}
		symmetric.Compact, symmetric.Audit = true, true
		if got := group.Search(t, symmetric); got != reduced || got.States >= first.States {
			t.Fatal(got, reduced, first)
		}
		group.Check = changed.Check
		if _, err := group.Explore(symmetric); !errors.Is(err, st.Violation("observer")) {
			t.Fatal(err)
		}
		// Interchangeable captured the edited offer even after it was restored.
		custom := m
		custom.Offer = func(st.ModelState, int) (string, int) { return "", 0 }
		custom = custom.Interchangeable(0, 2)
		custom.Offer = m.Offer
		if _, err := custom.Explore(symmetric); err == nil {
			t.Fatal("ignored captured offer")
		}
		compact := st.Options{Compact: true, Audit: true}
		if _, err := changed.Explore(compact); !errors.Is(err, st.Violation("observer")) {
			t.Fatal("compact check", err)
		}
		changed.Check = nil
		if got, err := changed.Explore(compact); err != nil || got != first {
			t.Fatal("cleared check", got, err)
		}
		changed.Initial = next
		var states, leaves []st.ModelState
		changed.Check = func(id st.ModelState) error { states = append(states, id); return nil }
		changed.Terminal = func(id st.ModelState) error { leaves = append(leaves, id); return nil }
		want := changed.Search(t, st.Options{})
		checks, terminals := states, leaves
		states, leaves = nil, nil
		got := changed.Search(t, compact)
		if got != want || got.Steps >= first.Steps || len(leaves) == 0 || !slices.Equal(checks, states) || !slices.Equal(terminals, leaves) {
			t.Fatal(got, want, states, checks, leaves, terminals)
		}
		changed.Resume = func(id st.ModelState, c st.Choice) st.ModelState { return id }
		if _, err := changed.Explore(compact); err == nil {
			t.Fatal("ignored replaced transition")
		}
		if got, err := m.Explore(st.Options{}); err != nil || got != first {
			t.Fatal(got, err)
		}
		// The scalar value read before pause has to survive until
		// the write. No implicit gate belongs in the ordinary view.
		for _, mode := range []st.ModelMode{st.ModelOptimized, st.ModelReference, st.ModelCompare} {
			shared, err := (st.ModelConfig{SharedMemory: true, Mode: mode}).Compile(count)
			if err != nil {
				t.Fatal(mode, err)
			}
			before := shared.Initial
			for _, label := range []string{label, "read", "pause", "write"} {
				got, n := shared.Offer(before, 0)
				if got != label || n != 1 {
					t.Fatal(mode, got, n, label)
				}
				before = shared.Resume(before, st.Choice{Actor: 0, Label: label})
			}
			if _, n := shared.Offer(before, 0); n != 0 {
				t.Fatal(mode, n)
			}
			if got, err := shared.Explore(st.Options{Exhaustive: true}); err != nil || !got.Complete || got.Runs != 70 {
				t.Fatal(mode, got, err)
			}
		}
		for range 4 {
			t.Run("parallel", func(t *testing.T) {
				t.Parallel()
				if m.Resume(m.Initial, choice) != next {
					t.Fatal("unstable state ID")
				}
				if got, err := m.Explore(st.Options{}); err != nil || got != first {
					t.Fatal(got, err)
				}
				edited := m
				edited.Initial = next
				var visited []st.ModelState
				edited.Check = func(id st.ModelState) error { visited = append(visited, id); return nil }
				if got, err := edited.Explore(compact); err != nil || got != want || !slices.Equal(visited, checks) {
					t.Fatal(got, err, visited)
				}
			})
		}
		mapped, err := st.Compile(scalarMap)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := mapped.Explore(st.Options{Compact: true, Audit: true}); err != nil || got.Steps != 1 {
			t.Fatal(got, err)
		}
		if _, err := st.Compile(unsupported); err == nil {
			t.Fatal("unsupported setup compiled")
		}
	})
}

func TestInvalidBinding(t *testing.T) {
	if os.Getenv("BOUNDARY_NEGATIVE") == "" {
		t.Skip("exercised by TestRunInvalidBinding")
	}
	st.Run(t, func(t *testing.T) {
		st.CheckCase(t, nil, func(s *st.Scenario, n *int) {
			s.Go("increment", func(*st.Actor) { *n++ })
		}, st.Options{})
	})
}
