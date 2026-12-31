package schedtest

import (
	"errors"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/loov/schedtest/internal/search"
)

// lostIncrements lets n actors read and write a counter in separate steps.
func lostIncrements(s *Scenario, h *History[int, int], n *int) {
	var counter atomic.Int32
	for range *n {
		s.Go("inc", func(*Actor) {
			id := h.Begin(1)
			v := counter.Load() + 1
			counter.Store(v)
			h.End(id, int(v))
		})
	}
}

// TestMinimizeLinearInputs shrinks a linearizability failure whose message
// lists a history that changes with every smaller input.
func TestMinimizeLinearInputs(t *testing.T) {
	step := func(n, add int) (int, int) { return n + add, n + add }
	run := func(n int) error {
		m, err := CompileLinearCase(ModelConfig{}, 0, step, n, lostIncrements)
		if err != nil {
			return err
		}
		_, err = m.Explore(Options{})
		return err
	}
	small, err := search.MinimizeInputs(4, func(n int) []int { return []int{n - 1} }, run)
	f, ok := errors.AsType[*Failure](err)
	if small != 2 || !ok || !errors.Is(err, Violation("history is not linearizable")) {
		t.Fatal(small, err)
	}
	if f.Shorter == nil {
		t.Fatal("schedule not reduced:", err)
	}
}

// TestViolationText says "at" only before a source location.
func TestViolationText(t *testing.T) {
	for v, want := range map[Violation]string{
		"case_test.go:17 x > 0":               "invariant failed at case_test.go:17 x > 0",
		"assert failed at a.go:3: f assert x": "assert failed at a.go:3: f assert x",
		"requires failed at a.go:3: f":        "requires failed at a.go:3: f",
		"ensures failed at a.go:3: f":         "ensures failed at a.go:3: f",
		"lock order failed at a.go:3: took A": "lock order failed at a.go:3: took A",
		"asserts failed at a.go:3":            "invariant failed: asserts failed at a.go:3",
		"lock order failed":                   "invariant failed: lock order failed",
		"history is not linearizable":         "invariant failed: history is not linearizable",
		"reference mismatch: got 2 at 1":      "invariant failed: reference mismatch: got 2 at 1",
	} {
		if v.Error() != want {
			t.Error(v.Error())
		}
		actual := &search.PanicFailure{Message: "panic: " + v.Error(), Value: v}
		same, err := sameOutcome(v, actual)
		other, issue := sameOutcome(v, &search.PanicFailure{Message: actual.Message})
		if err != nil || issue != nil || same || other {
			t.Errorf("native assertion confused with a panic containing %q", v)
		}
	}
}

// TestHistoryLimit panics on the call that Linearize could not check.
func TestHistoryLimit(t *testing.T) {
	var h History[int, int]
	for i := range 64 {
		h.End(h.Begin(i), i)
	}
	defer func() {
		if recover() == nil {
			t.Fatal("accepted a 65th call")
		}
	}()
	h.Begin(64)
}

// TestHistoryDiverged checks that a replay the model cannot follow adds a
// note to the report instead of replacing the failure with a panic.
func TestHistoryDiverged(t *testing.T) {
	m, err := Compile(func(s *Scenario) {
		s.Go("", func(a *Actor) { a.Step("x"); a.Fatal("boom") })
	})
	if err != nil {
		t.Fatal(err)
	}
	history := m.History
	m.History = func(events []Event) []WaitEdge {
		events[0].Choice.Variant = 7
		return history(events)
	}
	_, err = m.Explore(Options{})
	if err == nil || !strings.Contains(err.Error(), "boom") ||
		!strings.Contains(err.Error(), "no wait graph: model: internal error: history replay diverged at step 1") {
		t.Fatal(err)
	}
	m.History = func([]Event) []WaitEdge { panic("broken") }
	_, err = m.Explore(Options{})
	if err == nil || !strings.Contains(err.Error(), "no wait graph: panic: broken\n") || strings.Contains(err.Error(), "goroutine") {
		t.Error(err)
	}
	// The diagnostic replay can end in a different panic.
	failed := false
	m.Check = func(ModelState) error {
		if failed {
			panic("again")
		}
		failed = true
		return Violation("boom")
	}
	_, err = m.Explore(Options{})
	if err == nil || !strings.Contains(err.Error(), "it ended with: panic: again\n") || strings.Contains(err.Error(), "goroutine") {
		t.Error(err)
	}
	f, ok := errors.AsType[*Failure](err)
	if !ok {
		t.Fatal(err)
	}
	var html strings.Builder
	if err := f.WriteHTML(&html); err != nil || !strings.Contains(html.String(), "no wait graph: panic: broken") || !strings.Contains(html.String(), "it ended with: panic: again") {
		t.Error("missing diagnostic warnings", err)
	}
}
