package native

import (
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"testing"
	"time"

	"github.com/loov/schedtest/internal/search"
)

// TestSchedule round-trips a schedule containing a clock advance and a nonzero
// choice variant.
func TestSchedule(t *testing.T) {
	setup := func(r *Scheduler) {
		r.AfterFunc("alarm", time.Second, func(a *Actor) { a.Choose("pick", 2) })
	}
	var path []Choice
	stats, err := searchPaths(t, setup, Options{Schedule: "@1s,0,0.1", Trace: func(p []Choice) { path = p }})
	if err != nil || !stats.Replayed || stats.Runs != 1 || Schedule(path) != "@1s,0,0.1" || stats.Complete {
		t.Fatal(stats, err, path)
	}
	for _, bad := range []string{"@0s", "0", "@1s,0,0.2", "@1s,0,0,1", "1.-1", "xyz"} {
		if _, err := searchPaths(t, setup, Options{Schedule: bad}); err == nil {
			t.Fatal(bad)
		}
	}
}

// TestReplayDiagnostic checks that replay describes a failure at a clock step
// without blaming an actor.
func TestReplayDiagnostic(t *testing.T) {
	setup := func(r *Scheduler) {
		s := Scenario{r}
		var ran bool
		s.Go("named", func(*Actor) { ran = true })
		r.AfterFunc("alarm", time.Second, func(a *Actor) {})
		r.Check = func() error {
			if !ran {
				return Violation("timer first")
			}
			return nil
		}
	}
	_, err := searchPaths(t, setup, Options{})
	if err == nil || strings.Contains(err.Error(), "named") {
		t.Fatal(err)
	}
	_, err = searchPaths(t, setup, Options{Schedule: "0,1"})
	if err == nil || !strings.Contains(err.Error(), "-schedtest.replay=0,1") {
		t.Fatal(err)
	}
}

func TestInitialReplay(t *testing.T) {
	setup := func(r *Scheduler) {
		value := 0
		r.Go(func(a *Actor) { a.Await("wait", func() int { return 0 }) })
		r.State = func(s *State) { s.Int(value) }
		r.Nudge = func() { value++ }
		r.Blocked = func() error { return nil }
	}
	m := search.Machine[int]{Actors: 1, Offer: func(int, int) (string, int) { return "blocked", 0 },
		Resume: func(s int, c Choice) int { return 1 }, Terminal: func(s int) error { return Deadlock(0) }}
	for _, schedule := range []string{"", "[]"} {
		var traced string
		opts := Options{Schedule: schedule, Trace: func(p []Choice) { traced = Schedule(p) }}
		_, err := searchPaths(t, setup, opts)
		if !errors.Is(err, ErrLostWakeup) || traced != "[]" {
			t.Fatal(schedule, traced, err)
		}
		traced = ""
		_, err = m.Explore(opts)
		f, ok := errors.AsType[*Failure](err)
		if !ok || traced != "[]" || Schedule(f.Reproducer()) != "[]" || !strings.Contains(err.Error(), "-schedtest.replay='[]'") {
			t.Fatal(schedule, traced, err)
		}
	}
}

// TestPanicTypeMatches checks that panics whose values print alike match only
// if the values have one type, for a machine and for goroutines, where the
// cause wraps the panic. The recorded signature leaves the type out, since
// saved failure files hold it.
func TestPanicTypeMatches(t *testing.T) {
	type local int
	type text string
	values := []any{1, int8(1), "1", text("1"), local(1), errors.New("1"), fmt.Errorf("1%w", errors.New("")), Violation("1"), new(1), struct{}{}, nil}
	machine := func(v any) error {
		_, err := search.Machine[int]{Actors: 1,
			Offer:  func(int, int) (string, int) { return "x", 1 },
			Resume: func(int, Choice) int { panic(v) },
		}.Explore(Options{})
		return err
	}
	native := func(v any) error {
		_, err := Explore(t, func(s *Scenario) { s.Go("a", func(*Actor) { panic(v) }) }, Options{})
		return err
	}
	for name, run := range map[string]func(any) error{"machine": machine, "native": native} {
		for i, a := range values {
			f, ok := errors.AsType[*Failure](run(a))
			if !ok {
				t.Fatalf("%s: panic(%#v) passed", name, a)
			}
			for j, b := range values {
				if got := f.Matches(run(b)); got != (i == j) {
					t.Errorf("%s: %T matches %T = %v", name, a, b, got)
				}
			}
		}
	}
	a, b := machine(1).(*Failure).Cause, native("1").(*Failure).Cause
	if search.SamePanic(a, b) || !search.SamePanic(a, native(1).(*Failure).Cause) {
		t.Error("samePanic ignores the type")
	}
	if a, b := machine(1).(*Failure).Cause, machine("1").(*Failure).Cause; search.FailureSignature(a) != search.FailureSignature(b) {
		t.Error("the recorded signature changed")
	}

	// A smaller input must not trade one panic for the other.
	small, err := search.MinimizeInputs(2, func(n int) []int { return []int{n - 1} }, func(n int) error {
		if n == 1 {
			return machine("1")
		}
		return machine(1)
	})
	if small != 2 || err == nil {
		t.Errorf("minimized to %d, %v", small, err)
	}
}

// TestDiagnoseNativePanic checks that the value replay of a panic in a native
// actor counts as the same failure, and another panic does not.
func TestDiagnoseNativePanic(t *testing.T) {
	_, err := Explore(t, func(s *Scenario) {
		s.Go("a", func(*Actor) { panic("boom") })
	}, Options{})
	f, ok := errors.AsType[*Failure](err)
	if !ok {
		t.Fatal(err)
	}
	for _, text := range []string{"boom", "other"} {
		m := search.Machine[int]{Actors: 1,
			Offer:  func(int, int) (string, int) { return "a", 1 },
			Resume: func(int, Choice) int { panic(text) },
			Site:   func(int, int) string { return "a.go:1" },
		}
		search.DiagnosePlan(&m, f, Options{})
		if strings.Contains(f.Details, "did not reproduce") != (text == "other") {
			t.Errorf("replay ending in %q: %s", text, f.Details)
		}
	}
}

// TestPanicCause checks the wrapped error and recorded panic text.
func TestPanicCause(t *testing.T) {
	custom := errors.New("custom")
	var none *fs.PathError // its Unwrap panics
	for _, tt := range []struct {
		name      string
		run       func(*Actor)
		cause     error
		signature string
	}{
		{"Fatal", func(a *Actor) { a.Fatal("boom") }, Violation("boom"),
			"*fmt.wrapError actor 0: panic: invariant failed: boom"},
		{"error", func(*Actor) { panic(custom) }, custom,
			"*fmt.wrapError actor 0: panic: custom"},
		{"typed nil", func(*Actor) { panic(none) }, none,
			"*fmt.wrapError actor 0: panic: <nil>"},
	} {
		_, err := Explore(t, func(s *Scenario) { s.Go("a", tt.run) }, Options{})
		f, ok := errors.AsType[*Failure](err)
		if !ok || !errors.Is(err, tt.cause) {
			t.Errorf("%s: %v does not wrap %v", tt.name, err, tt.cause)
			continue
		}
		if got := search.FailureSignature(f.Cause); got != tt.signature {
			t.Errorf("%s: signature %q", tt.name, got)
		}
	}
}
