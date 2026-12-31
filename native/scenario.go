package native

import (
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/loov/schedtest/internal/search"
)

// Scenario groups actors and invariants for one run. When the search ends a
// path, actors exit at Step or Choose and run their defers. They may ignore
// the return values of both calls.
type Scenario struct{ *Scheduler }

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
		panic(search.Misuse("schedtest: nil actor"))
	}
	var site [1]uintptr
	runtime.Callers(3, site[:])
	a := s.Scheduler.Go(func(a *Actor) {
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
// for example when a matrix axis reaches zero. The compiled model
// accepts at most 1024 members per group.
func (s *Scenario) Group(name string, n int, fn func(*Actor)) {
	if n < 1 {
		panic(search.Misuse("schedtest: empty group"))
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
		panic(search.Misuse("schedtest: nil invariant"))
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

// forScenario makes actors exit on cancellation after running their
// defers. Direct Scheduler users handle the return from Step themselves.
func forScenario(setup func(*Scenario)) func(*Scheduler) {
	return func(r *Scheduler) {
		r.scenario = true
		setup(&Scenario{r})
	}
}

// Explore runs a native scenario and returns its first failure.
func Explore(t *testing.T, setup func(*Scenario), opts Options) (Stats, error) {
	t.Helper()
	return ExploreScheduler(t, forScenario(setup), opts)
}

// Eventually requires the condition to hold initially or after some step
// on every path. A native cycle requires a complete Scheduler.State fingerprint.
func (s *Scenario) Eventually(ok func() bool) {
	s.requireSetup("Eventually")
	if s.Progress != nil || ok == nil {
		panic(search.Misuse("schedtest: expected one eventual condition"))
	}
	s.Progress = ok
}

// Fatal ends the current path with an assertion failure. The report
// reads it as a failed invariant, see Violation.
func (a *Actor) Fatal(args ...any) {
	a.fatal(func() string { return strings.TrimSuffix(fmt.Sprintln(args...), "\n") })
}

// Fatalf ends the current path with a formatted assertion failure.
func (a *Actor) Fatalf(format string, args ...any) {
	a.fatal(func() string { return fmt.Sprintf(format, args...) })
}

// Record the assertion before the actor's defers run, even if a
// formatting method calls Goexit before it returns the message.
func (a *Actor) fatal(message func() string) {
	if a == nil || a.runOwner == nil || !a.runOwner.started {
		panic(Violation(message()))
	}
	a.stopped = true
	v := Violation("actor exited while formatting the assertion")
	defer func() { a.recordPanic(v, search.ActorAssertion) }()
	v = Violation(message())
	runtime.Goexit()
}

// Lanes declares a slice indexed by interchangeable actors in a copied
// scenario. Actor first+i owns data[i]. A captured index of a named
// int type can start at zero or first. Reserve that type for the
// actor's own index. Call once per parallel slice. Native runs
// ignore this declaration.
//
// Permuting these actors and their data must preserve every check. An
// actor may use its index to select its own element, as in data[id] or
// data[id:id+1:id+1], or that of the other actor of two, as in data[1-id].
// It may skip its own element in a loop over all of data. Symmetry is
// unavailable if it does something else with the index, such as checking
// id == 0, subscripting another slice, slicing data[id:], changing it or
// passing it to code that the model cannot follow. Explain names the line.
// The same goes for Actor.Index.
func (s *Scenario) Lanes[Elem any](first int, data []Elem) {}

// InferLanes declares count interchangeable actors starting at first.
// Each must run the same closure and index each captured slice directly
// by its own zero-based loop variable. Checks and other actors must
// preserve the symmetry. For slices in struct fields, slices indexed in
// called functions or an index that starts at first, use Lanes. Native
// runs ignore this declaration.
func (s *Scenario) InferLanes(first, count int) {}

// Scratch marks the current elements of data as temporary during setup.
// Each step must overwrite an element before reading it, including
// through aliases. The model discards the contents between steps.
// Native runs ignore this declaration.
func (s *Scenario) Scratch[Elem any](data []Elem) {}

// Transition checks a pair of observations around every scheduled step.
// Return a self-contained value such as an integer or a struct of counters.
// Both callbacks must be read-only.
func (s *Scenario) Transition[T comparable](observe func() T, valid func(before, after T) bool) {
	_, file, line, _ := runtime.Caller(1)
	if valid == nil {
		panic(search.Misuse("schedtest: nil transition callback"))
	}
	Transition(s, observe, func(before, after T) error {
		if !valid(before, after) {
			return Violation(fmt.Sprintf("%s:%d", filepath.Base(file), line))
		}
		return nil
	})
}

// Transition registers a native-only check that returns a custom error.
// For a scenario shared with compiled tests, use [Scenario.Transition].
func Transition[T comparable](s *Scenario, observe func() T, check func(before, after T) error) {
	s.requireSetup("Transition")
	if observe == nil || check == nil {
		panic(search.Misuse("schedtest: nil transition callback"))
	}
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
		return check(before, observe())
	}
}

// These calls return when the model executes them. Use a function
// variable so static analysis can also see the code after each call.
var requireModel = func(method string) {
	panic(search.Misuse("schedtest: " + method + " requires a compiled model"))
}

// Can reports whether an operation returns true on a private copy of
// the model state. Can returns false if the operation waits on
// a sync.Mutex, a sync.Cond or a context canceling its children.
// Use a deterministic operation without actor choices, channel communication,
// timer waits or goroutine creation.
func (s *Scenario) Can(operation func() bool) bool {
	requireModel("Can")
	return false
}

// Waiters counts actors waiting for notification on cond. A notified
// actor no longer counts, even while it waits to reacquire the lock.
// Only the compiled model can observe the wait set.
func (s *Scenario) Waiters(cond *sync.Cond) int {
	requireModel("Waiters")
	return 0
}

// Cover requires a serial model search to reach a state where ok
// holds. The predicate must be read-only. Replay reports the predicates
// reached on that path without requiring the others.
func (s *Scenario) Cover(name string, ok func() bool) {
	requireModel("Cover")
}

// Predicate names a read-only condition for Script.Expect, Script.Until
// and LookupPredicate.
// Register it during setup with a unique name. Ordinary searches and
// native runs do not evaluate it.
func (s *Scenario) Predicate(name string, ok func() bool) {
	s.requireSetup("Predicate")
	if name == "" || ok == nil {
		panic(search.Misuse("schedtest: expected a named predicate"))
	}
	if s.predicates[name] {
		panic(search.Misuse("schedtest: duplicate predicate " + name))
	}
	if s.predicates == nil {
		s.predicates = make(map[string]bool)
	}
	s.predicates[name] = true
}

// LeadsTo registers a recurring response on the compiled model.
// Both conditions are read-only and are evaluated at scheduling points.
func (s *Scenario) LeadsTo(name string, when, then func() bool) {
	requireModel("LeadsTo")
}
