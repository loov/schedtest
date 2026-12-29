package schedtest

import (
	"errors"
	"fmt"
	"io/fs"
	"math"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/loov/schedtest/internal/command"
)

// TestSchedule round-trips a schedule containing a clock advance and a nonzero
// choice variant.
func TestSchedule(t *testing.T) {
	setup := func(r *Scheduler) {
		r.AfterFunc("alarm", time.Second, func(a *Actor) { a.Choose("pick", 2) })
	}
	var path []Choice
	stats, err := search(t, setup, Options{Schedule: "@1s,0,0.1", Trace: func(p []Choice) { path = p }})
	if err != nil || !stats.Replayed || stats.Runs != 1 || Schedule(path) != "@1s,0,0.1" || stats.Complete {
		t.Fatal(stats, err, path)
	}
	for _, bad := range []string{"@0s", "0", "@1s,0,0.2", "@1s,0,0,1", "1.-1", "xyz"} {
		if _, err := search(t, setup, Options{Schedule: bad}); err == nil {
			t.Fatal(bad)
		}
	}
}

// TestFailure checks the path and diagnostic details of a failing transition.
func TestFailure(t *testing.T) {
	m := Machine[int]{Actors: 2,
		Offer: func(s, i int) (string, int) {
			if s&(1<<i) == 0 {
				return "pick", 1
			}
			return "", 0
		},
		Resume: func(s int, c Choice) int { return s | (1 << c.Actor) },
		Site:   func(s, i int) string { return "pick at source.go:17" },
		Check: func(s int) error {
			if s&2 != 0 {
				return Violation("source.go:20")
			}
			return nil
		},
	}
	stats, err := m.Explore(Options{})
	if stats.Steps != 2 || err == nil || !strings.Contains(err.Error(), "source.go:17") || !strings.Contains(err.Error(), "-schedtest.replay=1") {
		t.Fatal(stats, err)
	}
	if st, err := m.Explore(Options{Schedule: "1"}); st.Steps != 1 || err == nil || !strings.Contains(err.Error(), "source.go:20") {
		t.Fatal(st, err)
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
	_, err := search(t, setup, Options{})
	if err == nil || strings.Contains(err.Error(), "named") {
		t.Fatal(err)
	}
	_, err = search(t, setup, Options{Schedule: "0,1"})
	if err == nil || !strings.Contains(err.Error(), "-schedtest.replay=0,1") {
		t.Fatal(err)
	}
}

// TestMinimizeInputs shrinks both dimensions of a failing machine input.
func TestMinimizeInputs(t *testing.T) {
	// input varies the number of actors and the initial counter value
	// independently.
	type input struct{ Actors, N int }
	candidates := func(c input) []input {
		return []input{{c.Actors - 1, c.N}, {c.Actors, c.N - 1}}
	}
	run := func(c input) error {
		m := Machine[int]{Actors: c.Actors, Initial: c.N,
			Offer: func(s int, id int) (string, int) {
				if s&(1<<(id+6)) == 0 {
					return "add", 1
				}
				return "", 0
			},
			Resume: func(s int, c Choice) int { return s | 1<<(c.Actor+6) },
			Check: func(s int) error {
				if s&192 == 192 && s&63 >= 3 {
					return Violation("same")
				}
				return nil
			}}
		_, err := m.Explore(Options{})
		return err
	}
	if small, err := MinimizeInputs(input{4, 8}, candidates, run); small != (input{2, 3}) || err == nil {
		t.Fatal(small, err)
	}
}

// TestMinimizeInputsReplayFlag checks that every candidate gets a full search
// while -schedtest.replay holds the schedule of one input, and that the flag
// applies again afterwards, also when a search panics.
func TestMinimizeInputsReplayFlag(t *testing.T) {
	previous := *replayFlag
	t.Cleanup(func() { *replayFlag = previous })
	*replayFlag = "0"
	m := twoWriters()
	m.Check = func(s [2]int) error {
		if s[1] == 2 {
			return Violation("bad")
		}
		return nil
	}
	run := func(int) error {
		st, err := m.Explore(Options{})
		if st.Replayed {
			t.Error("replayed a candidate")
		}
		return err
	}
	if small, err := MinimizeInputs(3, func(n int) []int { return []int{max(n-1, 0)} }, run); small != 0 || err == nil {
		t.Error(small, err)
	}
	func() {
		defer func() { _ = recover() }()
		MinimizeInputs(3, nil, func(int) error { panic("stop") })
	}()
	if st, err := m.Explore(Options{}); err != nil || !st.Replayed {
		t.Error(st, err)
	}
}

// TestReplayFlagSkipsSymmetryWalk checks that the replay flag follows concrete
// actors without entering the symmetry search.
func TestReplayFlagSkipsSymmetryWalk(t *testing.T) {
	previous := *replayFlag
	*replayFlag = "0,1"
	t.Cleanup(func() { *replayFlag = previous })

	m := twoWriters()
	m.Canonical = func(s [2]int) [2]int { return s }
	m.walkFactory = func(m Machine[[2]int]) Machine[[2]int] {
		t.Fatal("selected a symmetry walk for replay")
		return m
	}
	for schedule, steps := range map[string]int{"": 2, "1": 1} {
		stats, err := m.Explore(Options{Symmetry: true, Schedule: schedule})
		if err != nil || stats.Steps != steps || stats.Complete {
			t.Fatal(schedule, stats, err)
		}
	}
}

func TestReplayIsDistinctFromSampling(t *testing.T) {
	m := Machine[int]{Actors: 2, Offer: func(s, i int) (string, int) {
		if s == 0 {
			return "step", 1
		}
		return "", 0
	}, Resume: func(int, Choice) int { return 1 }}
	for _, tc := range []struct {
		opts               Options
		replayed, complete bool
	}{
		{Options{}, false, true},
		{Options{MaxRuns: 1}, false, false},
		{Options{Schedule: "0"}, true, false},
	} {
		stats, err := m.Explore(tc.opts)
		if err != nil || stats.Replayed != tc.replayed || stats.Complete != tc.complete {
			t.Fatal(tc.opts, stats, err)
		}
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
	m := Machine[int]{Actors: 1, Offer: func(int, int) (string, int) { return "blocked", 0 },
		Resume: func(s int, c Choice) int { return 1 }, Terminal: func(s int) error { return Deadlock(0) }}
	for _, schedule := range []string{"", "[]"} {
		var traced string
		opts := Options{Schedule: schedule, Trace: func(p []Choice) { traced = Schedule(p) }}
		_, err := search(t, setup, opts)
		if !errors.Is(err, errLostWakeup) || traced != "[]" {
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
	small, err := MinimizeInputs(4, func(n int) []int { return []int{n - 1} }, run)
	f, ok := errors.AsType[*Failure](err)
	if small != 2 || !ok || !errors.Is(err, Violation("history is not linearizable")) {
		t.Fatal(small, err)
	}
	if f.Shorter == nil {
		t.Fatal("schedule not reduced:", err)
	}
}

// TestFailureMatches checks the one comparison that schedule and input
// minimization, linear.Minimize and SourceMutation share.
func TestFailureMatches(t *testing.T) {
	fail := func(err error) *Failure { return &Failure{Cause: err} }
	history := func(h string) error { return fmt.Errorf("%w: %s", Violation("history is not linearizable"), h) }
	for _, tc := range []struct {
		want, got error
		match     bool
	}{
		{history("[a b]"), fail(history("[a]")), true},
		{Deadlock(1), fail(Deadlock(0)), true},
		{&panicFailure{message: "panic: x", stack: "goroutine 1"}, fail(&panicFailure{message: "panic: x", stack: "goroutine 7"}), true},
		{&panicFailure{message: "panic: x", misuse: true}, fail(&panicFailure{message: "panic: x", misuse: true}), false},
		{&panicFailure{message: "panic: x"}, fail(&panicFailure{message: "panic: x", misuse: true}), false},
		{&panicFailure{message: "panic: x", misuse: true}, fail(&panicFailure{message: "panic: x"}), false},
		{errLostWakeup, fail(errLostWakeup), true},
		{Violation("a"), fail(Violation("b")), false},
		{Fault("x"), fail(errors.New("x")), false},
		{Violation("a"), Violation("a"), false},
		{errors.New("path longer than 5 steps"), fail(errors.New("path longer than 5 steps")), false},
	} {
		if got := fail(tc.want).Matches(tc.got); got != tc.match {
			t.Errorf("%v matches %v = %v", tc.want, tc.got, got)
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
		_, err := Machine[int]{Actors: 1,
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
	if samePanic(a, b) || !samePanic(a, native(1).(*Failure).Cause) {
		t.Error("samePanic ignores the type")
	}
	if a, b := machine(1).(*Failure).Cause, machine("1").(*Failure).Cause; failureSignature(a) != failureSignature(b) {
		t.Error("the recorded signature changed")
	}

	// A smaller input must not trade one panic for the other.
	small, err := MinimizeInputs(2, func(n int) []int { return []int{n - 1} }, func(n int) error {
		if n == 1 {
			return machine("1")
		}
		return machine(1)
	})
	if small != 2 || err == nil {
		t.Errorf("minimized to %d, %v", small, err)
	}
}

// TestProgressWaits keeps a starved actor out of the blocked actors when the
// failure is a cycle rather than a terminal state.
func TestProgressWaits(t *testing.T) {
	m := Machine[int]{Actors: 2,
		Offer: func(s, i int) (string, int) {
			if i == 0 {
				return "wait", 0
			}
			return "spin", 1
		},
		Resume:     func(s int, c Choice) int { return 0 },
		Site:       func(int, int) string { return "loop.go:1" },
		Terminal:   func(int) error { return Deadlock(0) },
		Eventually: func(int) bool { return false },
	}
	_, err := m.Explore(Options{})
	f, ok := errors.AsType[*Failure](err)
	if !ok || !errors.As(err, new(ProgressError)) || len(f.Waits) != 0 {
		t.Fatal(err)
	}
}

// TestDiagnoseTwice checks that a second diagnostic replay replaces the
// blocked actors instead of repeating them, and notes a replay that ends
// differently.
func TestDiagnoseTwice(t *testing.T) {
	m := Machine[int]{Actors: 1,
		Offer: func(s, i int) (string, int) {
			if s == 0 {
				return "step", 1
			}
			return "wait", 0
		},
		Resume:   func(s int, c Choice) int { return 1 },
		Site:     func(int, int) string { return "wait.go:1" },
		Terminal: func(int) error { return Deadlock(0) },
	}
	_, err := m.Explore(Options{})
	f, ok := errors.AsType[*Failure](err)
	if !ok || len(f.Waits) != 1 || len(f.Events) != 1 || len(f.Events[0].Changes) != 1 || f.Events[0].Changes[0].Field != "state" {
		t.Fatal(err)
	}
	m.diagnose(f, Options{}, false)
	if len(f.Waits) != 1 || strings.Contains(f.Details, "did not reproduce") {
		t.Fatal(f.Waits, f.Details)
	}
	m.Initial = 1
	_, err = m.Explore(Options{})
	if first, ok := errors.AsType[*Failure](err); !ok || len(first.Waits) != 1 || len(first.Path) != 0 {
		t.Error(err)
	}
	m.Initial = 0
	m.Terminal = func(int) error { return nil }
	m.diagnose(f, Options{}, false)
	if !strings.Contains(f.Details, "did not reproduce") {
		t.Fatal(f.Details)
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
		m := Machine[int]{Actors: 1,
			Offer:  func(int, int) (string, int) { return "a", 1 },
			Resume: func(int, Choice) int { panic(text) },
			Site:   func(int, int) string { return "a.go:1" },
		}
		m.diagnose(f, Options{}, false)
		if strings.Contains(f.Details, "did not reproduce") != (text == "other") {
			t.Errorf("replay ending in %q: %s", text, f.Details)
		}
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
		actual := &panicFailure{message: "panic: " + v.Error(), value: v}
		same, err := sameOutcome(v, actual)
		other, issue := sameOutcome(v, &panicFailure{message: actual.message})
		if err != nil || issue != nil || same || other {
			t.Errorf("native assertion confused with a panic containing %q", v)
		}
	}
}

// TestProgressMatch ignores where a cycle starts, which a smaller input
// moves, but tells a cycle from a path that stops.
func TestProgressMatch(t *testing.T) {
	f := &Failure{Cause: ProgressError{3}}
	if !f.Matches(&Failure{Cause: ProgressError{1}}) {
		t.Error("cycles at different steps differ")
	}
	if f.Matches(&Failure{Cause: ProgressError{-1}}) {
		t.Error("a cycle matches a stopped path")
	}
}

// TestOldSignature covers the old causes that the oldformat fixtures in
// cmd/schedtest cannot produce.
func TestOldSignature(t *testing.T) {
	for err, want := range map[error]string{
		Limitation("model: x"): "schedtest.Fault model: x",
		fmt.Errorf("%w in a native wait before its first step", Deadlock(1)): `*fmt.wrapError deadlock: actor 1 is blocked at ""`,
		Violation("a_test.go:3 x"):                                                  "schedtest.Violation invariant failed at a_test.go:3 x",
		Violation("requires failed at a.go:3: f requires x > 0"):                    "schedtest.Violation a.go:3: f requires x > 0",
		fmt.Errorf("wrapped: %w", Violation("assert failed at a.go:3: f assert x")): "schedtest.Violation a.go:3: f assert x",
		Violation("lock order failed at a.go:3: took p.a.mu while holding p.b.mu"):  "schedtest.Violation a.go:3: took p.a.mu while holding p.b.mu",
	} {
		if got := oldSignature(err); got != want {
			t.Errorf("got %q, want %q", got, want)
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

// TestPanicCause checks that a native failure keeps the error an actor
// panicked with, while its recorded signatures stay the same so saved
// failure files still match.
func TestPanicCause(t *testing.T) {
	custom := errors.New("custom")
	var none *fs.PathError // its Unwrap panics
	for _, tt := range []struct {
		name      string
		run       func(*Actor)
		cause     error
		signature string
		old       string
	}{
		{"Fatal", func(a *Actor) { a.Fatal("boom") }, Violation("boom"),
			"*fmt.wrapError actor 0: panic: invariant failed: boom",
			"*fmt.wrapError actor 0: panic: invariant failed at boom"},
		{"error", func(*Actor) { panic(custom) }, custom,
			"*fmt.wrapError actor 0: panic: custom",
			"*fmt.wrapError actor 0: panic: custom"},
		{"typed nil", func(*Actor) { panic(none) }, none,
			"*fmt.wrapError actor 0: panic: <nil>",
			"*fmt.wrapError actor 0: panic: <nil>"},
	} {
		_, err := Explore(t, func(s *Scenario) { s.Go("a", tt.run) }, Options{})
		f, ok := errors.AsType[*Failure](err)
		if !ok || !errors.Is(err, tt.cause) {
			t.Errorf("%s: %v does not wrap %v", tt.name, err, tt.cause)
			continue
		}
		if got := failureSignature(f.Cause); got != tt.signature {
			t.Errorf("%s: signature %q", tt.name, got)
		}
		if got := oldSignature(f.Cause); got != tt.old {
			t.Errorf("%s: old signature %q", tt.name, got)
		}
	}
}

func TestMinimizeRetryBudget(t *testing.T) {
	previous := command.Current
	defer func() { command.Current = previous }()
	command.Current = command.Request{Reports: t.TempDir(), Minimize: true}
	f := Failure{Cause: Violation("failed"), Path: make([]Choice, 500), requested: make([]Choice, 501)}
	for i := range f.Path {
		f.Path[i].Actor = i % 2
	}
	retries := 0
	f.minimize(func([]Choice) *Failure { retries++; return nil })
	if retries > 256 {
		t.Fatalf("%d retries", retries)
	}
}

func TestParallelMinimizeReplay(t *testing.T) {
	previous := *replayFlag
	*replayFlag = "0"
	defer func() { *replayFlag = previous }()
	started, resume, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		MinimizeInputs(0, nil, func(int) error {
			close(started)
			<-resume
			return nil
		})
	}()
	<-started
	st, err := twoWriters().Explore(Options{})
	close(resume)
	<-done
	if err != nil || !st.Replayed {
		t.Fatal(st, err)
	}
}

func TestSparseArrayChanges(t *testing.T) {
	var a, z struct{ Rows [512][2]int }
	z.Rows[507][1] = 1
	before, after := reflect.ValueOf(a), reflect.ValueOf(z)
	var e Event
	n := testing.AllocsPerRun(5, func() {
		e.Changes = e.Changes[:0]
		changes(&e, "", before, after)
	})
	if len(e.Changes) != 1 || e.Changes[0].Field != "Rows[507][1]" || n >= 512 {
		t.Fatalf("%.0f allocations for %+v", n, e.Changes)
	}
}

// Both runs fail the same check, but only the longer run passes through
// the first actor. Keep the original cause available through Unwrap.
func TestMinimizedDetails(t *testing.T) {
	m := Machine[int]{Actors: 2,
		Offer: func(s, i int) (string, int) {
			if s&(1<<i) == 0 {
				return "step", 1
			}
			return "", 0
		},
		Resume: func(s int, c Choice) int { return s | (1 << c.Actor) },
		Site:   func(int, int) string { return "step" },
		Check: func(s int) error {
			if s&2 != 0 {
				return fmt.Errorf("%w at state %d", Violation("broken"), s)
			}
			return nil
		},
	}
	_, err := m.Explore(Options{})
	f, ok := errors.AsType[*Failure](err)
	if !ok || Schedule(f.Reproducer()) != "1" || !strings.Contains(f.Unwrap().Error(), "state 3") {
		t.Fatal(err)
	}
	var html strings.Builder
	if err := f.WriteHTML(&html); err != nil {
		t.Fatal(err)
	}
	for _, output := range []string{f.Error(), html.String()} {
		if !strings.Contains(output, "state 2") || strings.Contains(output, "state 3") {
			t.Fatalf("wrong state in %.300s", output)
		}
	}
}

func TestDiagnoseProgress(t *testing.T) {
	m := Machine[int]{Actors: 1,
		Offer:      func(int, int) (string, int) { return "loop", 1 },
		Resume:     func(int, Choice) int { return 0 },
		Site:       func(int, int) string { return "loop.go:1" },
		Eventually: func(int) bool { return false },
	}
	_, err := m.Explore(Options{})
	f, ok := errors.AsType[*Failure](err)
	if !ok || !has[ProgressError](err) || strings.Contains(f.Details, "did not reproduce") {
		t.Fatal(err)
	}
	m.Changes = func(int, int) []Change { panic("broken diagnostics") }
	m.diagnose(f, Options{}, false)
	if !strings.Contains(f.Details, "did not reproduce") || !strings.Contains(f.Details, "broken diagnostics") {
		t.Fatal(f)
	}
}

func TestMinimizeInputsComparable(t *testing.T) {
	run := func(any) error { return &Failure{Cause: Violation("failed")} }
	for _, bad := range []any{[]int{1}, struct{ V any }{[]int{1}}} {
		for _, input := range []any{bad, 1} {
			_, err := MinimizeInputs(input, func(any) []any { return []any{bad} }, run)
			if err == nil || !strings.Contains(err.Error(), "comparable") {
				t.Fatal(err)
			}
		}
	}
	x, err := MinimizeInputs[any](1, func(any) []any { return []any{nil} }, run)
	if x != nil || !has[Violation](err) {
		t.Fatal(x, err)
	}
}

type reportCode int

func (reportCode) String() string { return "code" }

// The HTML report compares the recorded strings, so two distinct codes
// must remain distinguishable even when String prints the same label.
func TestChangeWithStringer(t *testing.T) {
	type state struct {
		Code  reportCode
		Value any
	}
	var event Event
	changes(&event, "", reflect.ValueOf(state{1, reportCode(2)}), reflect.ValueOf(state{2, reportCode(3)}))
	if len(event.Changes) != 2 {
		t.Fatal(event.Changes)
	}
	for _, c := range event.Changes {
		if c.Before == c.After {
			t.Errorf("%+v", c)
		}
	}
}

func TestInitialTimeline(t *testing.T) {
	f := Failure{Cause: Violation("initial state"), Path: []Choice{}}
	var html strings.Builder
	if err := f.WriteHTML(&html); err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{`id="prev" disabled`, `id="next" disabled`, `min="0" max="0" disabled`} {
		if !strings.Contains(html.String(), part) {
			t.Errorf("missing %s", part)
		}
	}
}

func TestMinimizeInputsZeroSigns(t *testing.T) {
	type input struct{ Value any }
	neg := math.Copysign(0, -1)
	for _, first := range []float64{0, neg} {
		second := -first
		x, err := MinimizeInputs(input{1.0}, func(input) []input { return []input{{first}, {second}} }, func(i input) error {
			v := i.Value.(float64)
			if v == 1 || math.Signbit(v) == math.Signbit(second) {
				return &Failure{Cause: Violation("failed")}
			}
			return nil
		})
		if !has[Violation](err) || x.Value != 0.0 || math.Signbit(x.Value.(float64)) != math.Signbit(second) {
			t.Fatal(x, err)
		}
	}
}

func TestMinimizeInputsNaN(t *testing.T) {
	for _, bad := range []any{math.NaN(), [1]any{complex(1, math.NaN())}} {
		for _, input := range []any{bad, 1} {
			calls := 0
			_, err := MinimizeInputs(input, func(any) []any { return []any{bad, 2} }, func(any) error { calls++; return &Failure{Cause: Violation("failed")} })
			if err == nil || !strings.Contains(err.Error(), "NaN") || calls > 1 {
				t.Errorf("%d trials: %v", calls, err)
			}
		}
	}
}

func TestDiagnosticPanicOrigins(t *testing.T) {
	failure := func(origin panicOrigin) *panicFailure {
		return &panicFailure{origin: origin, raw: Violation("boom"), message: "boom"}
	}
	for _, a := range []panicOrigin{actorPanic, callbackPanic, cleanupPanic, actorAssertion} {
		for _, b := range []panicOrigin{actorPanic, callbackPanic, cleanupPanic, actorAssertion} {
			p, q := failure(a), failure(b)
			want := a == b || a == actorPanic && b == callbackPanic || a == callbackPanic && b == actorPanic
			if samePanic(p, q) != want {
				t.Errorf("diagnostic origins %d and %d, want match %v", a, b, want)
			}
			if (&Failure{Cause: p}).Matches(&Failure{Cause: q}) != (a == b) {
				t.Errorf("failure origins %d and %d, want match %v", a, b, a == b)
			}
		}
	}
}
