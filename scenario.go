package schedtest

import (
	"fmt"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/loov/schedtest/internal/command"
)

// Scenario groups actors and invariants for one run. When the search ends a
// path, actors exit at Step or Choose and run their defers. They may ignore
// the return values of both calls.
type Scenario struct{ *Run }

// Go registers an actor. Every actor waits at a step with its name before
// fn runs, so the scheduler decides when it starts. An empty name becomes
// actorN, where N counts the actors registered before it. Goroutines that
// setup starts with a go statement do not count. The default name is not
// checked against other names, so avoid naming actors actorN yourself;
// a Script reports such a name as ambiguous.
func (s *Scenario) Go(name string, fn func(*Actor)) {
	if name == "" {
		name = fmt.Sprintf("actor%d", len(s.actors))
	}
	s.register(name, fn)
}

// register is called directly by Go and Group. The entry step reports
// their caller's position, since fn has not started yet.
func (s *Scenario) register(name string, fn func(*Actor)) {
	if fn == nil {
		panic(misuse("schedtest: nil actor"))
	}
	var site [1]uintptr
	runtime.Callers(3, site[:])
	a := s.Run.Go(func(a *Actor) {
		if a.park(offer{label: name, variants: 1, site: site[0]}) >= 0 {
			a.stepped = false
			fn(a)
		}
	})
	a.name = name
	a.exitOnStop = true
}

// Group registers n actors that run the same function, named name[0]
// to name[n-1]. n must be positive, so skip the call for an empty group,
// for example when a matrix axis reaches zero. The interpreter accepts at
// most 1024 members and generated machines at most 1048576.
func (s *Scenario) Group(name string, n int, fn func(*Actor)) {
	if n < 1 {
		panic(misuse("schedtest: empty group"))
	}
	for i := range n {
		s.register(fmt.Sprintf("%s[%d]", name, i), fn)
	}
}

// Invariant checks a predicate after every scheduled operation. It is not
// called on the state that setup leaves, before the first operation.
func (s *Scenario) Invariant(ok func() bool) {
	s.requireSetup("Invariant")
	if ok == nil {
		panic(misuse("schedtest: nil invariant"))
	}
	_, file, line, _ := runtime.Caller(1)
	prev := s.Check
	s.Check = func() error {
		if prev != nil {
			if err := prev(); err != nil {
				return err
			}
		}
		if !ok() {
			return Violation(fmt.Sprintf("%s:%d", filepath.Base(file), line))
		}
		return nil
	}
}

// Plan pairs a generated value machine with its goroutine implementation.
// Setup must recreate the initial state, checks and actors for each path.
type Plan[Snapshot comparable] struct {
	Machine[Snapshot]
	Setup func(*Run, Snapshot, func(Snapshot) error)
}

// Test explores copies of the generated plan's state.
func (p Plan[Snapshot]) Test(t *testing.T, opts Options) Stats {
	t.Helper()
	return p.Search(t, opts)
}

// Replay runs the generated actors as goroutines in a fresh synctest
// bubble for each path. Set Options.Schedule to run just one path. It
// checks the plan's Check, CheckTransition, Terminal and Eventually on the
// snapshots that Setup passes to its check callback, and refuses a plan
// with Responses.
func (p Plan[Snapshot]) Replay(t *testing.T, o Options) Stats {
	t.Helper()
	o.profileNative()
	stats, err := p.replay(t, o)
	reportRun(t, command.Native, o, stats, err)
	if err != nil {
		t.Fatal(err)
	}
	return stats
}

func (p Plan[Snapshot]) replay(t *testing.T, o Options) (Stats, error) {
	if p.Setup == nil {
		return Stats{}, fmt.Errorf("schedtest: missing replay setup")
	}
	m := reflect.ValueOf(p.Machine)
	for _, row := range machineHooks {
		if row.use&notInPlan != 0 && !m.FieldByName(row.name).IsZero() {
			return Stats{}, fmt.Errorf("schedtest: replay with goroutines cannot check %s", row.name)
		}
	}
	if len(p.goals) > 0 {
		return Stats{}, fmt.Errorf("schedtest: replay with goroutines cannot check Cover")
	}
	stats, err := runScenario(t, func(r *Run) {
		if p.CheckTransition == nil && p.Eventually == nil && p.Terminal == nil {
			p.Setup(r, p.Initial, p.Check)
			return
		}
		current := p.Initial
		if p.Eventually != nil {
			r.progress = func() bool { return p.Eventually(current) }
		}
		if p.Terminal != nil {
			r.final = func() error { return p.Terminal(current) }
		}
		if p.CheckTransition == nil {
			p.Setup(r, p.Initial, func(s Snapshot) error {
				current = s
				if p.Check != nil {
					return p.Check(s)
				}
				return nil
			})
			return
		}
		before := p.Initial
		var choice Choice
		p.Setup(r, p.Initial, func(s Snapshot) error {
			current = s
			return p.checkStep(before, choice, s)
		})
		observe := r.Before
		r.Before = func(c Choice) {
			before, choice = current, c
			if observe != nil {
				observe(c)
			}
		}
	}, o)
	if f, ok := find[*Failure](err); ok {
		p.diagnose(f, o, false)
	}
	return stats, err
}

// Test runs the scenario with goroutines in a fresh synctest bubble per path.
func Test(t *testing.T, setup func(*Scenario), opts Options) Stats {
	t.Helper()
	opts.profileNative()
	stats, err := Explore(t, setup, opts)
	reportRun(t, command.Native, opts, stats, err)
	if err != nil {
		t.Fatal(err)
	}
	return stats
}

// Explore runs a native scenario like Test and returns its first failure.
// Use it to compare outcomes with Machine.Explore.
func Explore(t *testing.T, setup func(*Scenario), opts Options) (Stats, error) {
	t.Helper()
	return runScenario(t, func(r *Run) {
		r.scenario = true
		setup(&Scenario{r})
	}, opts)
}

// Eventually requires the condition to hold initially or after some step
// on every path. A native cycle requires a complete Run.State fingerprint.
func (s *Scenario) Eventually(ok func() bool) {
	s.requireSetup("Eventually")
	if s.progress != nil || ok == nil {
		panic(misuse("schedtest: expected one eventual condition"))
	}
	s.progress = ok
}

// Fatal ends the current path with an assertion failure. The report
// reads it as a failed invariant, see Violation.
func (a *Actor) Fatal(args ...any) { a.fatal(strings.TrimSuffix(fmt.Sprintln(args...), "\n")) }

// Fatalf ends the current path with a formatted assertion failure.
func (a *Actor) Fatalf(format string, args ...any) { a.fatal(fmt.Sprintf(format, args...)) }

// Record the failure before unwinding so a deferred recover cannot hide it.
func (a *Actor) fatal(message string) {
	v := Violation(message)
	if a == nil || a.runOwner == nil || !a.runOwner.started {
		panic(v)
	}
	a.recordPanic(v)
	a.stopped = true
	runtime.Goexit()
}

// Transition checks a pair of observations around every scheduled step.
// Return a self-contained value such as an integer or a struct of counters.
// Both callbacks must be read-only.
func Transition[T comparable](s *Scenario, observe func() T, valid func(before, after T) bool) {
	s.requireSetup("Transition")
	if observe == nil || valid == nil {
		panic(misuse("schedtest: nil transition callback"))
	}
	_, file, line, _ := runtime.Caller(1)
	var before T
	prevBefore, prevCheck := s.Before, s.transition
	s.Before = func(c Choice) {
		if prevBefore != nil {
			prevBefore(c)
		}
		before = observe()
	}
	s.transition = func() error {
		if prevCheck != nil {
			if err := prevCheck(); err != nil {
				return err
			}
		}
		if !valid(before, observe()) {
			return Violation(fmt.Sprintf("%s:%d", filepath.Base(file), line))
		}
		return nil
	}
}

// These calls return when the interpreter executes them. Use a function
// variable so static analysis can also see the code after each call.
var interpreterOnly = func(method string) {
	panic(misuse("schedtest: " + method + " requires the interpreted runner"))
}

// Can reports whether an operation returns true on a private copy of
// the interpreted state. Can returns false if the operation waits on
// a sync.Mutex, a sync.Cond or a context canceling its children.
// Use a deterministic operation without actor choices, channel communication,
// timer waits or goroutine creation.
func (s *Scenario) Can(operation func() bool) bool {
	interpreterOnly("Can")
	return false
}

// Waiters counts actors waiting for notification on cond. A notified
// actor no longer counts, even while it waits to reacquire the lock.
// Only the interpreted runner can observe the wait set.
func (s *Scenario) Waiters(cond *sync.Cond) int {
	interpreterOnly("Waiters")
	return 0
}
