package search

import (
	"fmt"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/loov/schedtest/internal/search/visited"
)

// chainMachine takes six steps with one actor, so a second worker runs
// everything after the first step.
func chainMachine() Machine[int] {
	return Machine[int]{Actors: 1,
		Offer: func(s, _ int) (string, int) {
			if s < 6 {
				return "x", 1
			}
			return "", 0
		},
		Resume: func(s int, _ Choice) int { return s + 1 },
		Check: func(s int) error {
			if s == 5 {
				return Violation("bug")
			}
			return nil
		},
	}
}

// exitCallbacks holds one change per callback of a search. Each calls exit in
// the state 3, before the violation that the machine reaches in state 5.
var exitCallbacks = map[string]func(m *Machine[int], o *Options, exit func()){
	"Offer": func(m *Machine[int], _ *Options, exit func()) {
		offer := m.Offer
		m.Offer = func(s, i int) (string, int) { exitAt(s, exit); return offer(s, i) }
	},
	"Resume": func(m *Machine[int], _ *Options, exit func()) {
		resume := m.Resume
		m.Resume = func(s int, c Choice) int { exitAt(s, exit); return resume(s, c) }
	},
	"Delay": func(m *Machine[int], _ *Options, exit func()) {
		m.Check = nil // the clock comes after all steps of the actor
		m.Delay = func(s int) time.Duration { exitAt(s, exit); return 0 }
	},
	"Check": func(m *Machine[int], _ *Options, exit func()) {
		check := m.Check
		m.Check = func(s int) error { exitAt(s, exit); return check(s) }
	},
	"CheckTransition": func(m *Machine[int], _ *Options, exit func()) {
		m.CheckTransition = func(s int, _ Choice, _ int) error { exitAt(s, exit); return nil }
	},
	"Terminal": func(m *Machine[int], _ *Options, exit func()) {
		m.Check = nil
		m.Terminal = func(int) error { exit(); return Violation("bug") }
	},
	"Canonical": func(m *Machine[int], o *Options, exit func()) {
		o.Symmetry = true
		m.Canonical = func(s int) int { exitAt(s, exit); return s }
	},
	"Representative": func(m *Machine[int], o *Options, exit func()) {
		o.Symmetry = true
		m.Canonical = func(s int) int { return s }
		m.Representative = func(s, _ int) bool { exitAt(s, exit); return true }
	},
	"Access": func(m *Machine[int], o *Options, exit func()) {
		// Partial order asks for the accesses of an actor only while
		// another one sleeps.
		o.Reduction = ReductionPartialOrder
		m.Actors, m.Check = 2, nil
		m.Access = func(int, int) Access { exit(); return Access{Unknown: true} }
	},
	"Trace": func(m *Machine[int], o *Options, exit func()) {
		m.Check = nil // the path of a failure is traced after the search
		o.Trace = func([]Choice) { exit() }
	},
	"Site": func(m *Machine[int], _ *Options, exit func()) {
		// Site makes the failure report replay the path on the calling
		// goroutine, where the callback would exit again.
		m.Site = func(int, int) string { return "x" }
		m.Check = func(s int) error { exitAt(s, exit); return nil }
	},
	"with Eventually": func(m *Machine[int], _ *Options, exit func()) {
		m.Eventually = func(s int) bool { return s == 6 }
		m.Check = func(s int) error { exitAt(s, exit); return nil }
	},
	"Eventually": func(m *Machine[int], _ *Options, exit func()) {
		m.Check = nil
		m.Eventually = func(s int) bool { exitAt(s, exit); return s == 6 }
	},
	"Eventually at the start": func(m *Machine[int], _ *Options, exit func()) {
		m.Check = nil
		m.Eventually = func(int) bool { exit(); return true }
	},
	"FairActions": func(m *Machine[int], o *Options, exit func()) {
		m.Check = nil
		m.Offer = func(int, int) (string, int) { return "x", 1 }
		m.Resume = func(s int, _ Choice) int { return (s + 1) % 6 }
		m.Eventually = func(int) bool { return false }
		o.FairActions = []Action{func(Choice) bool { exit(); return true }}
	},
	"When": func(m *Machine[int], _ *Options, exit func()) {
		m.Check = nil
		m.Responses = []Response[int]{{Name: "end", When: func(s int) bool { exitAt(s, exit); return false }, Then: func(int) bool { return true }}}
	},
	"Then": func(m *Machine[int], _ *Options, exit func()) {
		m.Check = nil
		m.Responses = []Response[int]{{Name: "end", When: func(s int) bool { return s == 1 }, Then: func(s int) bool { exitAt(s, exit); return s == 6 }}}
	},
	"Check of the symmetry test": func(m *Machine[int], o *Options, exit func()) {
		// The search never asks the second actor to start, and only it
		// reaches 2 from 0.
		o.Symmetry = true
		m.Actors = 2
		m.Offer = func(s, _ int) (string, int) { return "x", max(0, 1-s) }
		m.Resume = func(s int, c Choice) int { return s + 1 + c.Actor }
		m.Canonical = func(s int) int { return min(s, 1) }
		m.Representative = func(_, i int) bool { return i == 0 }
		m.Check = func(s int) error {
			if s == 2 {
				exit()
			}
			return nil
		}
	},
	"Storage": func(m *Machine[int], o *Options, exit func()) {
		m.Check = nil
		m.StorageBytes = func() int64 { return 0 }
		o.Storage = func(StorageStats) { exit() }
	},
	"StorageBytes": func(m *Machine[int], o *Options, exit func()) {
		m.Check = nil
		m.StorageBytes = func() int64 { exit(); return 0 }
		o.Storage = func(StorageStats) {}
	},
	"Error of a failure": func(m *Machine[int], _ *Options, exit func()) {
		m.Check = func(s int) error {
			if s == 5 {
				return exitError{exit}
			}
			return nil
		}
	},
	"Format of a panic": func(m *Machine[int], _ *Options, exit func()) {
		m.Check = func(s int) error {
			if s == 5 {
				panic(exitFormat{exit})
			}
			return nil
		}
	},
	"Check in replay": func(m *Machine[int], o *Options, exit func()) {
		o.Schedule = "0,0,0"
		m.Check = func(s int) error { exitAt(s, exit); return nil }
	},
	"Trace in replay": func(m *Machine[int], o *Options, exit func()) {
		o.Schedule = "0,0,0,0,0,0"
		m.Check = nil
		o.Trace = func([]Choice) { exit() }
	},
	"OnCover in replay": func(m *Machine[int], o *Options, exit func()) {
		o.Schedule = "0,0,0,0,0,0"
		m.Check = nil
		m.bind.Goals = []Goal[int]{{"three", func(s int) bool { return s == 3 }}}
		o.OnCover = func(Witness) { exit() }
	},
	"with MaxRuns": func(m *Machine[int], o *Options, exit func()) {
		// The search runs serially, whatever Workers says.
		o.MaxRuns = 10
		m.Check = func(s int) error { exitAt(s, exit); return nil }
	},
	"with Responses": func(m *Machine[int], _ *Options, exit func()) {
		m.Responses = []Response[int]{{Name: "end", When: func(s int) bool { return s == 1 }, Then: func(s int) bool { return s == 6 }}}
		m.Check = func(s int) error { exitAt(s, exit); return nil }
	},
}

func exitAt(s int, exit func()) {
	if s == 3 {
		exit()
	}
}

// exitError and exitFormat leave the goroutine when something formats them.
type exitError struct{ exit func() }

func (e exitError) Error() string { e.exit(); return "error" }

type exitFormat struct{ exit func() }

func (e exitFormat) Format(fmt.State, rune) { e.exit() }

// exitKinds are the ways for a callback to leave its goroutine. The test
// handles are zero, so that they do not end this test.
var exitKinds = map[string]func(){
	"Goexit":  runtime.Goexit,
	"FailNow": func() { new(testing.T).FailNow() },
	"SkipNow": func() { new(testing.T).SkipNow() },
}

// TestCallbackExit checks that a search never passes when one of its
// callbacks ends the goroutine. A serial search runs on the goroutine of the
// caller and ends with it. Workers have to report the exit.
func TestCallbackExit(t *testing.T) {
	// With one processor, a search with several workers runs serially.
	for _, procs := range []int{1, 4} {
		restore := runtime.GOMAXPROCS(procs)
		for name, change := range exitCallbacks {
			for kind, exit := range exitKinds {
				for _, workers := range []int{1, 2, 4} {
					m, o := chainMachine(), Options{Workers: workers}
					change(&m, &o, exit)
					st, err, returned := exploreApart(t, m, o)
					where := fmt.Sprintf("%s, %s, %d workers on %d processors", name, kind, workers, procs)
					if workers == 1 {
						if returned {
							t.Errorf("%s: the serial search returned %+v, %v", where, st, err)
						}
						continue
					}
					if !returned {
						t.Errorf("%s: the search ended the calling goroutine", where)
					} else if err == nil || st.Complete || !strings.Contains(err.Error(), "exited its goroutine") {
						t.Errorf("%s: %+v, %v", where, st, err)
					}
				}
			}
		}
		runtime.GOMAXPROCS(restore)
	}
}

// exploreApart searches m on another goroutine and tells whether Explore
// returned or ended it.
func exploreApart(t *testing.T, m Machine[int], o Options) (st Stats, err error, returned bool) { //nolint:revive // returned tells whether the others are set.
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		st, err = m.Explore(o)
		returned = true
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the search hangs")
	}
	return st, err, returned
}

// exitReports holds one change per callback that runs after the workers found
// the violation in state 5. Each calls exit only there.
var exitReports = map[string]func(m *Machine[int], o *Options, exit func()){
	"Site": func(m *Machine[int], _ *Options, exit func()) {
		m.Site = func(int, int) string { exit(); return "x" }
	},
	"Changes": func(m *Machine[int], _ *Options, exit func()) {
		m.Site = func(int, int) string { return "x" }
		m.Changes = func(int, int) []Change { exit(); return nil }
	},
	"History": func(m *Machine[int], _ *Options, exit func()) {
		m.Site = func(int, int) string { return "x" }
		m.History = func([]Event) []WaitEdge { exit(); return nil }
	},
	"Trace": func(_ *Machine[int], o *Options, exit func()) {
		o.Trace = func([]Choice) { exit() }
	},
	"Eventually": func(m *Machine[int], _ *Options, exit func()) {
		m.Eventually = func(s int) bool { exitAt(s, exit); return s == 6 }
	},
	"Storage": func(m *Machine[int], o *Options, exit func()) {
		m.StorageBytes = func() int64 { return 0 }
		o.Storage = func(StorageStats) { exit() }
	},
	"StorageBytes": func(m *Machine[int], o *Options, exit func()) {
		m.StorageBytes = func() int64 { exit(); return 0 }
		o.Storage = func(StorageStats) {}
	},
	// The callbacks below pass in the search and exit in the replays that
	// build the report. A replay takes the steps from the start again.
	"Offer": func(m *Machine[int], _ *Options, exit func()) {
		m.Site = func(int, int) string { return "x" }
		offer, again := m.Offer, exitAgain(4, exit)
		m.Offer = func(s, i int) (string, int) { again(s); return offer(s, i) }
	},
	"Resume": func(m *Machine[int], _ *Options, exit func()) {
		m.Site = func(int, int) string { return "x" }
		resume, again := m.Resume, exitAgain(4, exit)
		m.Resume = func(s int, c Choice) int { again(s); return resume(s, c) }
	},
	"Delay": func(m *Machine[int], _ *Options, exit func()) {
		m.Site = func(int, int) string { return "x" }
		m.Offer = func(int, int) (string, int) { return "", 0 }
		again := exitAgain(4, exit)
		m.Delay = func(s int) time.Duration { again(s); return 1 }
	},
	"Check": func(m *Machine[int], _ *Options, exit func()) {
		m.Site = func(int, int) string { return "x" }
		check, again := m.Check, exitAgain(4, exit)
		m.Check = func(s int) error { again(s); return check(s) }
	},
	"CheckTransition": func(m *Machine[int], _ *Options, exit func()) {
		m.Site = func(int, int) string { return "x" }
		// Check fails in state 5 before the last transition gets here.
		again := exitAgain(3, exit)
		m.CheckTransition = func(s int, _ Choice, _ int) error { again(s); return nil }
	},
	"Terminal": func(m *Machine[int], _ *Options, exit func()) {
		m.Site = func(int, int) string { return "x" }
		m.Check = nil
		again := exitAgain(6, exit)
		m.Terminal = func(s int) error { again(s); return Violation("bug") }
	},
	"When": func(m *Machine[int], _ *Options, exit func()) {
		// The response search finds the violation, and the replay of its
		// path asks When again.
		m.Check = nil
		again := exitAgain(1, exit)
		m.Responses = []Response[int]{{Name: "end", When: func(s int) bool { again(s); return s == 1 }, Then: func(int) bool { return false }}}
	},
	"Then": func(m *Machine[int], _ *Options, exit func()) {
		m.Check = nil
		again := exitAgain(6, exit)
		m.Responses = []Response[int]{{Name: "end", When: func(s int) bool { return s == 1 }, Then: func(s int) bool { again(s); return false }}}
	},
	"FairActions": func(m *Machine[int], o *Options, exit func()) {
		m.Check = nil
		m.Site = func(int, int) string { return "x" }
		m.Offer = func(int, int) (string, int) { return "x", 1 }
		m.Resume = func(s int, _ Choice) int { return (s + 1) % 6 }
		m.Eventually = func(int) bool { return false }
		// The search asks for each step while it builds the witness, and
		// the replay asks again.
		calls := 0
		o.FairActions = []Action{func(Choice) bool {
			if calls++; calls > 12 {
				exit()
			}
			return true
		}}
	},
}

// exitAgain returns a function that calls exit when it sees the state for the
// second time.
func exitAgain(state int, exit func()) func(int) {
	var seen atomic.Bool
	return func(s int) {
		if s == state && seen.Swap(true) {
			exit()
		}
	}
}

// TestCallbackExitReport checks that an exit during the report of a failure
// does not hide the failure.
func TestCallbackExitReport(t *testing.T) {
	for _, procs := range []int{1, 4} {
		restore := runtime.GOMAXPROCS(procs)
		for name, change := range exitReports {
			if procs == 1 && name == "Eventually" {
				continue // a serial search asks it before it reaches the violation
			}
			for kind, exit := range exitKinds {
				for _, workers := range []int{1, 2, 4} {
					m, o := chainMachine(), Options{Workers: workers}
					change(&m, &o, exit)
					st, err, returned := exploreApart(t, m, o)
					where := fmt.Sprintf("%s, %s, %d workers on %d processors", name, kind, workers, procs)
					if workers == 1 {
						if returned {
							t.Errorf("%s: the serial search returned %+v, %v", where, st, err)
						}
						continue
					}
					if !returned {
						t.Errorf("%s: the search ended the calling goroutine", where)
						continue
					}
					f, ok := Find[*Failure](err)
					if !ok || st.Complete || !ModelFailure(f.Cause) || len(f.Path) < 5 || f.Reproducer() == nil {
						t.Errorf("%s: %+v, %v", where, st, err)
					} else if !strings.Contains(err.Error(), "exited its goroutine") {
						t.Errorf("%s: the report does not mention the exit:\n%v", where, err)
					}
				}
			}
		}
		runtime.GOMAXPROCS(restore)
	}
}

// TestCallbackPanicReport checks that a panic of a callback that the search
// does not recover still reaches the caller with several workers.
func TestCallbackPanicReport(t *testing.T) {
	for _, workers := range []int{1, 2} {
		m := chainMachine()
		m.Check = nil
		m.StorageBytes = func() int64 { return 0 }
		func() {
			defer func() {
				if v := recover(); v != "storage" {
					t.Errorf("%d workers: recovered %v", workers, v)
				}
			}()
			m.Explore(Options{Workers: workers, Storage: func(StorageStats) { panic("storage") }})
		}()
	}
}

// TestCallbackExitSlot checks that a worker returns its slot and counts when
// a callback ends its goroutine.
func TestCallbackExitSlot(t *testing.T) {
	x := traversal[int]{machine: chainMachine(), opts: Options{Workers: 3, MaxSteps: 10}, copies: visited.NewCopies[int](0)}
	var slots chan *traversal[int]
	x.machine.Check = func(s int) error {
		if s == 1 {
			slots = x.idle
		}
		exitAt(s, runtime.Goexit)
		return nil
	}
	if err := x.parallel(); err == nil || x.stats.Steps != 3 || x.stats.Complete {
		t.Errorf("%+v, %v", x.stats, err)
	}
	if len(slots) != 3 {
		t.Errorf("%d of 3 slots returned", len(slots))
	}
}

// TestCallbackExitReplay checks that the report of an exit does not print or
// export a schedule. A replay without Workers would end the
// goroutine of the test instead of failing it.
func TestCallbackExitReplay(t *testing.T) {
	if runtime.GOMAXPROCS(0) < 2 {
		defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(2))
	}
	m := chainMachine()
	m.Check = func(s int) error { exitAt(s, runtime.Goexit); return nil }
	_, err := m.Explore(Options{Workers: 2})
	f, ok := Find[*Failure](err)
	if !ok || len(f.Path) != 3 {
		t.Fatalf("%v", err)
	}
	if path := f.Reproducer(); path != nil {
		t.Errorf("the exit has the schedule %q", Schedule(path))
	}
	if text := f.Error(); strings.Contains(text, "schedtest.replay") || !strings.Contains(text, "steps: ") {
		t.Errorf("report:\n%s", text)
	}
	if opts, err := f.ReplayOptions(); err == nil {
		t.Errorf("exported %s", opts)
	}
}

// An error method can return normally inside sound, then exit when
// the search inspects the failure or its replay.
type exitOnUnwrap struct{ calls atomic.Int32 }

func (*exitOnUnwrap) Error() string { return "failed check" }
func (e *exitOnUnwrap) Unwrap() error {
	if e.calls.Add(1) > 1 {
		runtime.Goexit()
	}
	return nil
}

type exitOnForeignAs struct{}

func (exitOnForeignAs) Error() string { return "failed check" }
func (exitOnForeignAs) As(target any) bool {
	if _, ok := target.(*exitOnForeignAs); !ok {
		runtime.Goexit()
	}
	return false
}
func TestCallbackExitDuringClassification(t *testing.T) {
	for _, o := range []Options{{Workers: 2}, {Workers: 2, MaxRuns: 1}} {
		for _, cause := range []error{new(exitOnUnwrap), exitOnForeignAs{}} {
			m := chainMachine()
			m.Check = func(s int) error {
				if s == 5 {
					return cause
				}
				return nil
			}
			if o.MaxRuns == 0 {
				m.Eventually = func(int) bool { return true }
			}
			m.Site = func(int, int) string { return "step" }
			stats, err, returned := exploreApart(t, m, o)
			if !returned || err == nil || stats.Complete {
				t.Errorf("%T, MaxRuns=%d: returned=%t, complete=%t, err=%T", cause, o.MaxRuns, returned, stats.Complete, err)
				continue
			}
			if _, ok := cause.(*exitOnUnwrap); ok {
				if f, ok := err.(*Failure); !ok || f.Cause == cause || f.Reproducer() != nil {
					t.Errorf("unsafe failure after Unwrap exited: %T", err)
				}
			} else if f, ok := err.(*Failure); !ok || f.Cause != cause || !strings.Contains(f.Details, "exited its goroutine") {
				t.Errorf("lost failure or replay exit: %T", err)
			}
		}
	}
}
