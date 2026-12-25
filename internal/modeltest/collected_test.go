package modeltest

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"unsafe"

	"github.com/loov/schedtest"
)

// churn allocates more in total than the model allows at once, then blocks.
func churn(s *schedtest.Scenario) {
	sum := 0
	s.Go("worker", func(a *schedtest.Actor) {
		for i := range 6 {
			buf := make([]int, 200_000)
			buf[i] = 1
			sum += buf[i]
			a.Step("next")
		}
		var mu sync.Mutex
		mu.Lock()
		mu.Lock()
	})
}

// TestHistoryKeepsGarbage checks that a failure report still explains a
// deadlock when the search had to collect garbage to reach it.
func TestHistoryKeepsGarbage(t *testing.T) {
	m, err := schedtest.Compile(churn)
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(schedtest.Options{})
	f, ok := errors.AsType[*schedtest.Failure](err)
	if !ok || len(f.WaitFor) != 1 || f.WaitFor[0].Operation != "Mutex.Lock" || f.WaitFor[0].AcquiredBy != 0 {
		t.Fatal(err)
	}
	if len(f.Events) == 0 || len(f.Events[len(f.Events)-1].Sync) == 0 {
		t.Fatal("no synchronization in the last step")
	}
}

// TestHistoryStopsAtLimit checks that a report on the allocation limit does
// not describe locks and waits past the point where the run stopped.
func TestHistoryStopsAtLimit(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		var mu sync.Mutex
		var keep []int
		s.Go("worker", func(a *schedtest.Actor) {
			mu.Lock()
			keep = make([]int, 600_000)
			a.Step("more")
			keep[0] = len(make([]int, 600_000))
			mu.Lock()
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(schedtest.Options{})
	f, ok := errors.AsType[*schedtest.Failure](err)
	if !ok || !errors.As(err, new(schedtest.Limitation)) || len(f.Events) != 3 {
		t.Fatal(err)
	}
	if len(f.WaitFor) != 0 {
		t.Errorf("reported a wait after the limit: %v", err)
	}
	if len(f.Events[1].Sync) == 0 {
		t.Errorf("no synchronization in the completed step: %v", err)
	}
}

// TestHistoryAfterLimitation checks that the report keeps the locks and
// waits of a step that finished before a check met a model limitation.
func TestHistoryAfterLimitation(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		var mu sync.Mutex
		locked := false
		s.Go("worker", func(a *schedtest.Actor) {
			mu.Lock()
			locked = true
			mu.Lock()
		})
		schedtest.Transition(s, func() bool { return locked }, func(_, after bool) bool {
			for after {
			}
			return true
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(schedtest.Options{})
	f, ok := errors.AsType[*schedtest.Failure](err)
	if !ok || !errors.As(err, new(schedtest.Limitation)) || len(f.Events) == 0 {
		t.Fatal(err)
	}
	if len(f.Events[len(f.Events)-1].Sync) == 0 || len(f.WaitFor) != 1 {
		t.Errorf("lost the last step: %v", err)
	}
}

// TestCompareMemoryLimit checks that the reference runner, which keeps
// garbage, reports its memory limit instead of a mismatch.
func TestCompareMemoryLimit(t *testing.T) {
	m, err := (schedtest.ModelConfig{Mode: schedtest.ModelCompare}).Compile(churn)
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(schedtest.Options{})
	if _, ok := errors.AsType[schedtest.Limitation](err); !ok || strings.Contains(err.Error(), "mismatch") {
		t.Fatal(err)
	}
}

// TestCompareLimitFailure checks that the comparison reports a failure of
// the optimized runner in the step where the reference runs out of memory.
func TestCompareLimitFailure(t *testing.T) {
	m, err := (schedtest.ModelConfig{Mode: schedtest.ModelCompare}).Compile(func(s *schedtest.Scenario) {
		s.Go("worker", func(a *schedtest.Actor) {
			for i := range 6 {
				buf := make([]int, 200_000)
				if i == 5 && buf[i] == 0 {
					panic("last round")
				}
				a.Step("next")
			}
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(schedtest.Options{})
	if err == nil || !strings.Contains(err.Error(), "allocation limit") || !strings.Contains(err.Error(), "last round") {
		t.Fatal(err)
	}
}

// TestMovedChange checks that a trace does not report a variable as written
// when the collector only moved the object it points to.
func TestMovedChange(t *testing.T) {
	type pair struct {
		y    *int
		list []int
		box  any
	}
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		var x *int
		var p pair
		s.Go("worker", func(a *schedtest.Actor) {
			x = new(int)
			n := new(int)
			p = pair{n, make([]int, 2), n}
			a.Step("drop")
			x = nil
			a.Step("grow")
			p.list = append(p.list, 1)
			a.Step("fail")
			if x == nil {
				panic("stop")
			}
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(schedtest.Options{})
	f, ok := errors.AsType[*schedtest.Failure](err)
	if !ok || len(f.Events) != 4 {
		t.Fatal(err)
	}
	names := func(e schedtest.Event) string {
		var out []string
		for _, c := range e.Changes {
			out = append(out, c.Field)
		}
		return strings.Join(out, " ")
	}
	if got := names(f.Events[1]); got != "x" {
		t.Errorf("dropping x changed %q", got)
	}
	if got := names(f.Events[2]); got != "p.list" {
		t.Errorf("append changed %q", got)
	}
}

// TestReplacedChange checks that a trace reports a write that replaces one
// allocated object with another, and leaves out one that stores the same.
func TestReplacedChange(t *testing.T) {
	type node struct{ next *node }
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		var head *node
		var box any
		s.Go("worker", func(a *schedtest.Actor) {
			head = &node{}
			box = head
			a.Step("push")
			head = &node{next: head}
			a.Step("box")
			box = &node{}
			a.Step("same")
			head = head.next
			head = &node{next: head}
			box = any(box)
			a.Step("fail")
			a.Fatal("stop")
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(schedtest.Options{})
	f, ok := errors.AsType[*schedtest.Failure](err)
	if !ok || len(f.Events) != 5 {
		t.Fatal(err)
	}
	for i, want := range []string{"head box", "head", "box", "head", ""} {
		var got []string
		for _, c := range f.Events[i].Changes {
			got = append(got, c.Field)
		}
		if strings.Join(got, " ") != want {
			t.Errorf("step %d changed %q, want %q", i+1, got, want)
		}
	}
}

// emptySlice selects how TestEmptySliceStates builds its slice.
type emptySlice struct {
	limit int
	raw   bool
}

// TestEmptySliceStates checks that a slice without capacity does not split
// states by whether a collection has seen it.
func TestEmptySliceStates(t *testing.T) {
	states := func(limit int, raw bool) int {
		m, err := schedtest.CompileCase(emptySlice{limit, raw}, func(s *schedtest.Scenario, in emptySlice) {
			var arr [4]int
			var p *int
			s.Go("allocate", func(a *schedtest.Actor) {
				c := a.Choose("value", 2)
				a.Step("allocate")
				p = new(int)
				*p = c
				a.Step("end")
				p = nil
			})
			s.Go("hold", func(a *schedtest.Actor) {
				e := arr[1:1:in.limit]
				if in.raw {
					e = unsafe.Slice(&arr[1], 0)
				}
				a.Step("hold")
				if len(e) != 0 {
					panic("not empty")
				}
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		return m.Search(t, schedtest.Options{}).States
	}
	empty := states(1, false)
	if spare := states(2, false); empty != spare {
		t.Errorf("%d states without capacity, %d with", empty, spare)
	}
	if raw := states(1, true); empty != raw {
		t.Errorf("%d states without capacity, %d from unsafe.Slice", empty, raw)
	}
}

func TestChangeIdentityAfterCollection(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		type pair struct {
			P *int
			I any
		}
		var p pair
		s.Go("replace", func(a *schedtest.Actor) {
			for range 2 {
				n := new(int)
				p = pair{n, n}
				a.Step("next")
			}
			p = pair{}
			a.Step("done")
			if p.P == nil {
				a.Fatal("stop")
			}
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(schedtest.Options{})
	f, ok := errors.AsType[*schedtest.Failure](err)
	if !ok || len(f.Events) != 4 {
		t.Fatal(err)
	}
	last := map[string]string{}
	for _, event := range f.Events[:3] {
		if len(event.Changes) != 2 {
			t.Fatalf("step %d: %v", event.Step, event.Changes)
		}
		for _, c := range event.Changes {
			if prev, ok := last[c.Field]; ok && prev != c.Before {
				t.Errorf("%s changed from %s to %s between steps", c.Field, prev, c.Before)
			}
			last[c.Field] = c.After
		}
	}

	// A caller can replace the default display without replacing History.
	custom := schedtest.Change{Field: "custom", Before: "x", After: "y"}
	m.Changes = func(schedtest.ModelState, schedtest.ModelState) []schedtest.Change { return []schedtest.Change{custom} }
	_, err = m.Explore(schedtest.Options{})
	f, ok = errors.AsType[*schedtest.Failure](err)
	if !ok || len(f.Events) != 4 {
		t.Fatal(err)
	}
	for _, e := range f.Events {
		if len(e.Changes) != 1 || e.Changes[0] != custom {
			t.Fatalf("lost custom changes: %v", e.Changes)
		}
	}
}
