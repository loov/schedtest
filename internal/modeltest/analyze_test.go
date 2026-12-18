package modeltest

import (
	"encoding/base64"
	"errors"
	"html"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/loov/schedtest"
)

// externalCode calls a library function outside the model's supported set.
func externalCode() string { return strconv.FormatInt(42, 16) }

// fixedCode stands in for strconv.FormatInt and checks that the original argument
// reaches the replacement.
func fixedCode(n int64, base int) string {
	if n != 42 || base != 16 {
		panic("unexpected input")
	}
	return "fixed"
}

var sharedCounter int

// TestPreflight checks that analysis reports unsupported operations even
// inside conditional branches.
func TestPreflight(t *testing.T) {
	_, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("bad", func(a *schedtest.Actor) {
			if a.Index() > 0 {
				sharedCounter++
				_ = externalCode()
			}
			go println("unsupported")
		})
	})
	if err == nil {
		t.Fatal("missing errors")
	}
	for _, want := range []string{"analyze_test.go:", "externalCode", "strconv.FormatInt", "mutable global", "sharedCounter", "unsupported instruction", "→"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("missing %q: %v", want, err)
		}
	}
}

// TestReplacement checks that the model redirects the library call and
// preserves its argument.
func TestReplacement(t *testing.T) {
	setup := func(s *schedtest.Scenario) {
		s.Go("read", func(*schedtest.Actor) {
			if externalCode() != fixedCode(42, 16) {
				panic("unexpected result")
			}
		})
	}
	cfg := schedtest.ModelConfig{Mode: schedtest.ModelCompare, Replace: map[string]string{"strconv.FormatInt": "fixedCode"}}
	m, err := cfg.Compile(setup)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Explore(schedtest.Options{}); err != nil {
		t.Fatal(err)
	}
	if _, err := schedtest.Compile(setup); err == nil {
		t.Fatal("state leaked across compilations")
	}
	cfg.Replace["strconv.FormatInt"] = "externalCode"
	if _, err := cfg.Compile(setup); err == nil || !strings.Contains(err.Error(), "signature") {
		t.Fatal(err)
	}
}

// TestAssertions checks that actor failures retain their formatted arguments
// across runners.
func TestAssertions(t *testing.T) {
	setup := func(s *schedtest.Scenario) {
		s.Go("", func(a *schedtest.Actor) {
			if a.Choose("choose", 2) == 1 {
				a.Fatalf("bad value %d %q", 3, "foo")
			}
		})
	}
	_, err := schedtest.Explore(t, setup, schedtest.Options{})
	if err == nil || !strings.Contains(err.Error(), "bad value 3") {
		t.Fatal(err)
	}
	m, err := schedtest.Compile(setup)
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(schedtest.Options{})
	if err == nil || !strings.Contains(err.Error(), `bad value 3 "foo"`) {
		t.Fatal(err)
	}
	m, err = schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("", func(*schedtest.Actor) { t.Helper(); t.Errorf("got %d, want %d", 1, 2) })
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(schedtest.Options{})
	if err == nil || !strings.Contains(err.Error(), "got 1, want 2") {
		t.Fatal(err)
	}
}

// TestWaitGraph checks the wait edges reported for a pair of blocked actors.
func TestWaitGraph(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		var a, b sync.Mutex
		var count int
		s.Go("left", func(*schedtest.Actor) { a.Lock(); defer a.Unlock(); b.Lock(); count++; b.Unlock() })
		s.Go("right", func(*schedtest.Actor) { b.Lock(); defer b.Unlock(); a.Lock(); count++; a.Unlock() })
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(schedtest.Options{})
	var failure *schedtest.Failure
	if !errors.As(err, &failure) || len(failure.WaitFor) != 2 {
		t.Fatal(err)
	}
	for i, edge := range failure.WaitFor {
		if edge.Actor != i || edge.AcquiredBy != 1-i {
			t.Fatal(edge)
		}
	}
	var graph, report strings.Builder
	if err := failure.WriteWaitGraph(&graph); err != nil {
		t.Fatal(err)
	}
	if err := failure.WriteHTML(&report); err != nil {
		t.Fatal(err)
	}
	src := "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(graph.String()))
	if !strings.Contains(html.UnescapeString(report.String()), src) {
		t.Error("report does not contain the rendered SVG")
	}
	for _, want := range []string{"<svg", "actor 0", "actor 1", "Mutex.Lock", "last acquired by"} {
		if !strings.Contains(graph.String(), want) {
			t.Errorf("missing %q in SVG", want)
		}
	}
	if !strings.Contains(failure.Timeline(), "lock ") {
		t.Fatal(failure)
	}
}

// TestConditionWaitGraph checks how a blocked condition wait appears in a
// failure's wait graph.
func TestConditionWaitGraph(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		var mu sync.Mutex
		c := sync.NewCond(&mu)
		s.Go("", func(*schedtest.Actor) { c.Signal(); mu.Lock(); defer mu.Unlock(); c.Wait() })
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(schedtest.Options{})
	var f *schedtest.Failure
	if !errors.As(err, &f) || len(f.WaitFor) != 1 {
		t.Fatal(err)
	}
	e := f.WaitFor[0]
	if e.Operation != "Cond.Wait" || e.AcquiredBy != -1 || e.LastNotify == 0 || e.LastNotify >= e.Since {
		t.Fatal(e)
	}
	var graph strings.Builder
	if err := f.WriteWaitGraph(&graph); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(graph.String(), "Cond.Wait") || strings.Contains(graph.String(), "acquired by") {
		t.Fatal("incorrect condition wait edges")
	}
}

// TestMinimizeFault removes unrelated steps from a schedule that triggers an
// execution fault.
func TestMinimizeFault(t *testing.T) {
	setup := func(s *schedtest.Scenario) {
		s.Go("unrelated", func(*schedtest.Actor) {})
		s.Go("bad", func(*schedtest.Actor) { panic("failed") })
	}
	m, err := schedtest.Compile(setup)
	if err != nil {
		t.Fatal(err)
	}
	_, native := schedtest.Explore(t, setup, schedtest.Options{})
	_, copied := m.Explore(schedtest.Options{})
	for _, err := range []error{native, copied} {
		var f *schedtest.Failure
		if !errors.As(err, &f) || schedtest.Schedule(f.Shorter) != "1" {
			t.Fatal(err)
		}
	}
}

// TestWakeHistory checks that a wakeup can be traced back to the event that
// released the waiter.
func TestWakeHistory(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		var mu sync.Mutex
		c := sync.NewCond(&mu)
		var phase int
		s.Go("", func(*schedtest.Actor) { mu.Lock(); phase++; c.Wait(); mu.Unlock(); panic("awake") })
		s.Go("", func(*schedtest.Actor) { mu.Lock(); c.Broadcast(); mu.Unlock() })
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(schedtest.Options{Graph: new(schedtest.StateGraph)})
	var f *schedtest.Failure
	if !errors.As(err, &f) || !strings.Contains(f.Cause.Error(), "awake") {
		t.Fatal(err)
	}
	var wait, wake int
	for _, e := range f.Events {
		for _, action := range e.Sync {
			if strings.HasPrefix(action, "wait ") {
				wait = e.Step
			}
			if action == "wake actor 0" {
				wake = e.Step
				if !slices.Contains(e.Causes, wait) {
					t.Fatal(e)
				}
			}
		}
	}
	if wait == 0 || wake == 0 || !slices.Contains(f.Events[len(f.Events)-1].Causes, wake) {
		t.Fatal(f.Events)
	}
	var b strings.Builder
	if err := f.WriteHTML(&b); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Explored graph", "./analyze_test.go#L", "after step", "Actor timeline"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("missing %q", want)
		}
	}
}

// lazyLog evaluates the message callback only when logging is enabled.
func lazyLog(enabled bool, f func() string) {
	if enabled {
		_ = f()
	}
}

// disabledLog captures the message in a branch eliminated by a constant
// condition.
func disabledLog(f func() string) {
	const enabled = false
	if enabled {
		lazyLog(true, func() string { return f() })
	}
}

// TestUnusedCallback distinguishes an unreachable formatting callback from one
// that invokes unsupported code.
func TestUnusedCallback(t *testing.T) {
	schedtest.ModelConfig{}.Check(t, func(s *schedtest.Scenario) {
		n := 1
		s.Go("", func(*schedtest.Actor) { disabledLog(func() string { return strconv.FormatInt(int64(n), 16) }) })
	}, schedtest.Options{})
	_, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("", func(*schedtest.Actor) { lazyLog(true, func() string { return externalCode() }) })
	})
	if err == nil || !strings.Contains(err.Error(), "strconv.FormatInt") {
		t.Fatal(err)
	}
}

// TestChannelHistory traces the received value back to the send that supplied
// it.
func TestChannelHistory(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		c := make(chan int, 1)
		s.Go("producer", func(*schedtest.Actor) { c <- 42 })
		s.Go("consumer", func(*schedtest.Actor) {
			value := <-c
			if value == 42 {
				panic("observed")
			}
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(schedtest.Options{})
	var f *schedtest.Failure
	if !errors.As(err, &f) {
		t.Fatal(err)
	}
	last := f.Events[len(f.Events)-1]
	if !strings.Contains(last.Site, "value := <-c") {
		t.Fatal(last)
	}
	for _, step := range last.Causes {
		if f.Events[step-1].Choice.Actor == 0 {
			return
		}
	}
	t.Fatal("receive has no link to producer", f.Events)
}

// TestWaitReason checks that a blocked WaitGroup reports its outstanding
// count.
func TestWaitReason(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		var wg sync.WaitGroup
		wg.Add(2)
		s.Go("", func(*schedtest.Actor) { wg.Wait() })
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(schedtest.Options{})
	var f *schedtest.Failure
	if !errors.As(err, &f) || len(f.WaitFor) != 1 || f.WaitFor[0].Reason != "counter is 2" {
		t.Fatal(err)
	}
}

func TestFormattedDiagnostic(t *testing.T) {
	m, err := schedtest.CompileCase(-17, func(s *schedtest.Scenario, n int) {
		s.Go("reader", func(a *schedtest.Actor) {
			panic("row " + strconv.Itoa(n) + " ready=" + strconv.FormatBool(n >= 0))
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Explore(schedtest.Options{}); err == nil || !strings.Contains(err.Error(), "row -17 ready=false") {
		t.Fatal(err)
	}
}

// TestGoroutinesRange reports an out-of-range bound once rather than once
// per go statement.
func TestGoroutinesRange(t *testing.T) {
	_, err := (schedtest.ModelConfig{Goroutines: 2000}).Compile(func(s *schedtest.Scenario) {
		s.Go("spawn", func(*schedtest.Actor) {
			go func() {}()
			go func() {}()
		})
	})
	if err == nil || strings.Count(err.Error(), "Goroutines") != 1 {
		t.Fatal(err)
	}
}
