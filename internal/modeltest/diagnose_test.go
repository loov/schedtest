package modeltest

import (
	"context"
	"encoding/base64"
	"errors"
	"html"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/native"
)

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
	_, err := native.Explore(t, setup, schedtest.Options{})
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
	if failure.Events[0].Causes == nil || strings.Contains(report.String(), "Dependencies were not recorded") {
		t.Error("missing history for interpreted steps")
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
	_, native := native.Explore(t, setup, schedtest.Options{})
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
	for _, want := range []string{"Explored graph", "./diagnose_test.go#L", "after step", "Actor timeline"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("missing %q", want)
		}
	}
}

//schedtest:requires t.n < limit
//schedtest:ensures t.n == old(t.n)
func (t *tally) below(limit int) {}

// TestContractHistory checks that a contract that holds adds no causes to
// the step that runs it, and that one that fails does.
func TestContractHistory(t *testing.T) {
	for _, tt := range []struct {
		limit  int
		want   string
		causes []int
	}{
		{9, "stop", []int{2}},
		{1, "tally.below requires t.n < limit", []int{2, 1}},
	} {
		m, err := schedtest.CompileCase(tt.limit, func(s *schedtest.Scenario, limit int) {
			var c tally
			s.Go("write", func(*schedtest.Actor) { c.n = 1 })
			s.Go("check", func(a *schedtest.Actor) { a.Step("check"); c.below(limit); panic("stop") })
		})
		if err != nil {
			t.Fatal(err)
		}
		_, err = m.Explore(schedtest.Options{Schedule: "0,1,1"})
		var f *schedtest.Failure
		if !errors.As(err, &f) || !strings.Contains(f.Cause.Error(), tt.want) {
			t.Fatal(err)
		}
		if got := f.Events[2].Causes; !slices.Equal(got, tt.causes) {
			t.Errorf("limit %d: causes %v, want %v", tt.limit, got, tt.causes)
		}
	}
}

func callBelow(f func(limit int)) { f(0) }

func deferBelow(t *tally) {
	below := t.below
	defer below(0)
}

type belower interface{ below(limit int) }

func invokeBelow(t belower) { t.below(0) }

type embedsTally struct{ *tally }

// TestRequiresCaller checks that a failed requires names the function that
// made the call, also when a wrapper runs the method for it.
func TestRequiresCaller(t *testing.T) {
	for want, setup := range map[string]func(*schedtest.Scenario){
		"callBelow": func(s *schedtest.Scenario) {
			s.Go("", func(*schedtest.Actor) { callBelow(new(tally).below) })
		},
		"deferBelow": func(s *schedtest.Scenario) {
			s.Go("", func(*schedtest.Actor) { deferBelow(new(tally)) })
		},
		"invokeBelow": func(s *schedtest.Scenario) {
			s.Go("", func(*schedtest.Actor) { invokeBelow(embedsTally{new(tally)}) })
		},
	} {
		m, err := schedtest.Compile(setup)
		if err != nil {
			t.Fatal(err)
		}
		_, err = m.Explore(schedtest.Options{})
		var f *schedtest.Failure
		if !errors.As(err, &f) || !strings.Contains(f.Cause.Error(), "tally.below requires t.n < limit, called from diagnose_test.go:") ||
			!strings.HasSuffix(f.Cause.Error(), " "+want) {
			t.Errorf("want a call from %s, got %v", want, err)
		}
	}
}

//schedtest:ensures t.n == old(t.n)
func (t *tally) steady(a *schedtest.Actor) { a.Step("inside") }

//schedtest:ensures t.n == old (t.n)
func (t *tally) steadySpaced(a *schedtest.Actor) { a.Step("inside") }

// TestOldHistory checks that a failed ensures blames the write that its old
// value read, besides the one that changed the value.
func TestOldHistory(t *testing.T) {
	for _, spaced := range []bool{false, true} {
		testOldHistory(t, spaced)
	}
}

func testOldHistory(t *testing.T, spaced bool) {
	m, err := schedtest.CompileCase(spaced, func(s *schedtest.Scenario, spaced bool) {
		var c tally
		s.Go("first", func(*schedtest.Actor) { c.n = 1 })
		s.Go("second", func(*schedtest.Actor) { c.n = 2 })
		s.Go("check", func(a *schedtest.Actor) {
			if spaced {
				c.steadySpaced(a)
			} else {
				c.steady(a)
			}
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(schedtest.Options{Schedule: "0,2,1,2"})
	var f *schedtest.Failure
	if !errors.As(err, &f) || !strings.Contains(f.Cause.Error(), "ensures t.n == old") {
		t.Fatal(err)
	}
	if got := f.Events[3].Causes; !slices.Equal(got, []int{2, 3, 1}) {
		t.Errorf("causes %v, want the step before, the second write and the first", got)
	}
	if got := f.Events[1].Causes; len(got) != 0 {
		t.Errorf("saving the old value added causes %v", got)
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

// TestFormattedDiagnostic keeps strconv output from a case input in an
// actor panic message.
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

// TestOneWordChanges checks that a change to a struct or array of one word
// names its field or element and formats the value with its type.
func TestOneWordChanges(t *testing.T) {
	type label struct{ Text string }
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		name := &label{}
		var slots [1]bool
		s.Go("", func(a *schedtest.Actor) {
			name.Text = "set"
			slots[0] = true
			a.Fatal("stop")
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(schedtest.Options{})
	for _, want := range []string{`complit.Text=""→"set"`, "slots[0]=false→true"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("missing %s in %v", want, err)
		}
	}
}

// TestReplacedContext checks the history of a step that cancels one context and
// creates another, which changes the model's list of contexts.
func TestReplacedContext(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("worker", func(a *schedtest.Actor) {
			_, stop := context.WithCancel(context.Background())
			a.Step("replace")
			stop()
			_, stop = context.WithCancel(context.Background())
			panic("found")
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(schedtest.Options{})
	if fault, ok := errors.AsType[schedtest.Fault](err); !ok || !strings.HasSuffix(fault.Error(), "panic: found") {
		t.Fatalf("want panic: found, got %v", err)
	}
	f, ok := errors.AsType[*schedtest.Failure](err)
	if !ok || !slices.ContainsFunc(f.Path, func(c schedtest.Choice) bool { return c.Label == "replace" }) {
		t.Fatalf("want replace in failure path, got %v", err)
	}
}

//schedtest:ensures old(t.n) >= 0
func (t *tally) callsCheck(a *schedtest.Actor) {
	a.Step("inside")
	t.small()
}

func (t *tally) small() {
	//schedtest:snapshot before = t.n
	//schedtest:assert t.n < before
}

//schedtest:ensures old(t.n) >= 0
func (t *tally) checksNew(a *schedtest.Actor) {
	a.Step("inside")
	//schedtest:assert t.n < 2
}

func threshold(n int) bool { return n < 2 }

//schedtest:ensures old(t.n) >= 0
func (t *tally) checksThreshold(a *schedtest.Actor) {
	a.Step("inside")
	//schedtest:assert threshold(t.n)
}

func (t *tally) checksTwice(a *schedtest.Actor, first bool) {
	if first {
		//schedtest:snapshot earlier = t.n
		//schedtest:assert earlier >= 0
	}
	//schedtest:snapshot before = t.n
	a.Step("inside")
	//schedtest:assert t.n < before+2
}

// moves saves a value and compares it with what another actor wrote before.
func (c *tally) moves(a *schedtest.Actor) {
	//schedtest:snapshot earlier = c.n
	a.Step("between")
	//schedtest:assert earlier == 0
}

// TestSnapshotHistory checks that a failed check shows the value of a snapshot
// and blames the step that wrote it.
func TestSnapshotHistory(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		var c tally
		s.Go("write", func(*schedtest.Actor) { c.n = 7 })
		s.Go("check", func(a *schedtest.Actor) { c.moves(a) })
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
	if !slices.ContainsFunc(last.Causes, func(step int) bool { return f.Events[step-1].Choice.Actor == 0 }) {
		t.Errorf("causes %v do not blame the write\n%v", last.Causes, err)
	}
	if !strings.Contains(err.Error(), "earlier=7") || strings.Contains(err.Error(), "schedtest_") {
		t.Errorf("want the value of the snapshot, got %v", err)
	}
}

// TestOldHistoryScope checks that a failed check blames only the saved
// values it can use: none for a check without any, even if it calls a
// function whose name ends in old, none of a caller, and none that an
// earlier call saved.
func TestOldHistoryScope(t *testing.T) {
	for name, schedule := range map[string]string{
		"callee": "0,3,2,3",
		"no old": "0,3,2,3",
		"suffix": "0,3,2,3",
		"stale":  "0,3,1,3,2,3",
	} {
		t.Run(name, func(t *testing.T) {
			m, err := schedtest.CompileCase(name, func(s *schedtest.Scenario, name string) {
				var c tally
				s.Go("decoy", func(*schedtest.Actor) { c.n = 1 })
				s.Go("mid", func(*schedtest.Actor) { c.n = 0 })
				s.Go("break", func(*schedtest.Actor) { c.n = 5 })
				s.Go("check", func(a *schedtest.Actor) {
					switch name {
					case "callee":
						c.callsCheck(a)
					case "no old":
						c.checksNew(a)
					case "suffix":
						c.checksThreshold(a)
					default:
						c.checksTwice(a, true)
						c.checksTwice(a, false)
					}
				})
			})
			if err != nil {
				t.Fatal(err)
			}
			_, err = m.Explore(schedtest.Options{Schedule: schedule})
			var f *schedtest.Failure
			if !errors.As(err, &f) {
				t.Fatal(err)
			}
			t.Log(err)
			last := f.Events[len(f.Events)-1]
			for _, step := range last.Causes {
				if f.Events[step-1].Choice.Actor == 0 {
					t.Errorf("causes %v blame the write of decoy at step %d", last.Causes, step)
				}
			}
		})
	}
}

func TestCapturedTestingAlias(t *testing.T) {
	type test = testing.T
	type ptr = *test
	var tt ptr = t
	schedtest.Check(t, func(s *schedtest.Scenario) {
		tt.Helper()
		s.Go("check", func(*schedtest.Actor) {
			if tt == nil {
				panic("missing test")
			}
			tt.Helper()
		})
	}, schedtest.Options{})
	type otherPtr = *int
	var other otherPtr
	_, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("bad capture", func(*schedtest.Actor) { _ = other })
	})
	if err == nil || !strings.Contains(err.Error(), "captured variable") {
		t.Errorf("want a capture error, got %v", err)
	}
}

// Upstream tests often include the entire input in a diagnostic, even
// when the only assertion is about one element.
func TestCompositeDiagnostics(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("check", func(a *schedtest.Actor) {
			x := []int{1}
			if x[0] != 1 {
				t.Fatal(x)
			}
			m := map[string]int{"x": 2}
			if a.Choose("report", 2) != 0 {
				t.Errorf("got %v %v %v, want %d", x, m, &x[0], m["x"])
			}
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(schedtest.Options{})
	if err == nil || !strings.Contains(err.Error(), "got ([]int) (map[string]int) (*int), want 2") {
		t.Fatal(err)
	}
}

// Inspecting a parked channel after replay must not add the sender
// to the causal chain of an unrelated failure.
func TestChannelWaitHistory(t *testing.T) {
	for _, capacity := range []int{1, 2} {
		m, err := schedtest.CompileCase(capacity, func(s *schedtest.Scenario, n int) {
			c := make(chan int, n)
			s.Go("fill", func(*schedtest.Actor) { c <- 1 })
			s.Go("offer", func(*schedtest.Actor) { c <- 2 })
			s.Go("fail", func(a *schedtest.Actor) { a.Step("before"); panic("stop") })
		})
		if err != nil {
			t.Fatal(err)
		}
		_, err = m.Explore(schedtest.Options{Schedule: "0,0,1,2,2"})
		var f *schedtest.Failure
		if !errors.As(err, &f) || len(f.Events) != 5 {
			t.Fatal(err)
		}
		if got := f.Events[4].Causes; !slices.Equal(got, []int{4}) {
			t.Errorf("capacity %d: causes %v, want [4]", capacity, got)
		}
	}
}

// A condition wait explains a notification, but not a subsequent rendezvous.
func TestChannelAfterCondHistory(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		var mu sync.Mutex
		c := sync.NewCond(&mu)
		ch := make(chan int)
		s.Go("wait", func(*schedtest.Actor) {
			mu.Lock()
			c.Wait()
			mu.Unlock()
			<-ch
			panic("received")
		})
		s.Go("notify", func(a *schedtest.Actor) {
			mu.Lock()
			c.Broadcast()
			mu.Unlock()
			a.Step("send")
			ch <- 1
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	// 2 waits, 4 wakes, 5 parks on ch and 7 sends.
	_, err = m.Explore(schedtest.Options{Schedule: "0,0,1,1,0,1,1,0"})
	var f *schedtest.Failure
	if !errors.As(err, &f) || len(f.Events) != 8 {
		t.Fatal(err)
	}
	if !slices.Contains(f.Events[3].Causes, 2) || !slices.Equal(f.Events[6].Causes, []int{6, 5}) {
		t.Fatal(f.Events)
	}
}

func TestEmptySelectWait(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("blocked", func(*schedtest.Actor) { select {} })
		s.Go("ready", func(*schedtest.Actor) {
			select {
			default:
			}
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(schedtest.Options{})
	var f *schedtest.Failure
	if !errors.As(err, &f) || len(f.WaitFor) != 1 {
		t.Fatal(err)
	}
	if e := f.WaitFor[0]; e.Actor != 0 || e.Operation != "select" || e.Reason == "" || e.AcquiredBy != -1 {
		t.Fatal(e)
	}
}

// The actor that waits can be the one running the initializer.
func TestRecursiveOnceWait(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		var once sync.Once
		s.Go("init", func(*schedtest.Actor) {
			once.Do(func() { once.Do(func() {}) })
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(schedtest.Options{})
	var f *schedtest.Failure
	if !errors.As(err, &f) || len(f.WaitFor) != 1 {
		t.Fatal(err)
	}
	if e := f.WaitFor[0]; e.Operation != "Once.Do" || e.Reason != "initializer has not returned" {
		t.Fatal(e)
	}
}
