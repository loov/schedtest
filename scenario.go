package schedtest

import (
	"fmt"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/loov/schedtest/internal/scheduler"
)

// Scenario groups actors and invariants for one run. When the search ends a
// path, actors exit at Step or Choose and run their defers. They may ignore
// the return values of both calls.
type Scenario struct{ *Run }

// Go registers an actor. Every actor waits at a step with its name before
// fn runs, so the scheduler decides when it starts. An empty name becomes
// actor0, actor1 and so on, by registration order.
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
		panic("schedtest: nil actor")
	}
	var site [1]uintptr
	runtime.Callers(3, site[:])
	a := s.Run.Go(func(a *Actor) {
		if a.park(offer{label: name, variants: 1, site: site[0]}) >= 0 {
			fn(a)
		}
	})
	a.name = name
	a.exitOnStop = true
}

// Group registers n actors that run the same function, named name[0]
// to name[n-1].
func (s *Scenario) Group(name string, n int, fn func(*Actor)) {
	if n < 1 {
		panic("schedtest: empty group")
	}
	for i := range n {
		s.register(fmt.Sprintf("%s[%d]", name, i), fn)
	}
}

// Invariant checks a predicate after every scheduled operation.
func (s *Scenario) Invariant(ok func() bool) {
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

func (p Plan[Snapshot]) test(t *testing.T, o Options) Stats {
	t.Helper()
	if o.Replay {
		if p.Setup == nil {
			t.Fatal("schedtest: missing replay setup")
		}
		o.commandOptions(true)
		stats, err := runScenario(t, o, func(r *Run) {
			check := p.Check
			if p.Eventually != nil {
				current := p.Initial
				r.progress = func() bool { return p.Eventually(current) }
				check = func(s Snapshot) error {
					current = s
					if p.Check != nil {
						return p.Check(s)
					}
					return nil
				}
			}
			p.Setup(r, p.Initial, check)
		})
		reportRun(t, o, stats, err)
		if err != nil {
			if f, ok := err.(*Failure); ok {
				p.diagnose(f, false)
			}
			t.Fatal(err)
		}
		return stats
	}
	return p.Search(t, o)
}

// Option configures Test.
type Option func(*Options)

// Replay runs a generated plan with goroutines in a fresh synctest bubble
// for each path.
func Replay(o *Options) { o.Replay = true }

// Exhaustive disables state merging. Use only for finite scenarios.
func Exhaustive(o *Options) { o.Exhaustive = true }

// WithOptions applies the nonzero fields of opts and keeps the rest, so
// it can appear anywhere among the options. A later option overrides an
// earlier one that sets the same field. WithOptions cannot clear a field.
func WithOptions(opts Options) Option {
	return func(o *Options) {
		dst, src := reflect.ValueOf(o).Elem(), reflect.ValueOf(opts)
		for i := range src.NumField() {
			if f := src.Field(i); !f.IsZero() {
				dst.Field(i).Set(f)
			}
		}
	}
}

// Test runs a func(*Scenario) with goroutines. For a generated Plan it
// explores copies of the state unless Replay selects goroutines.
func Test(t *testing.T, scenario any, options ...Option) Stats {
	t.Helper()
	var opts Options
	for _, option := range options {
		option(&opts)
	}
	switch s := scenario.(type) {
	case func(*Scenario):
		opts.commandOptions(true)
		stats, err := Explore(t, s, opts)
		reportRun(t, opts, stats, err)
		if err != nil {
			t.Fatal(err)
		}
		return stats
	case interface {
		test(*testing.T, Options) Stats
	}:
		return s.test(t, opts)
	default:
		t.Fatalf("schedtest: expected func(*Scenario) or Plan, got %T", scenario)
		return Stats{}
	}
}

// Explore runs a native scenario like Test and returns its first failure.
// Use it to compare outcomes with Machine.Explore.
func Explore(t *testing.T, setup func(*Scenario), opts Options) (Stats, error) {
	t.Helper()
	return runScenario(t, opts, func(r *Run) {
		r.scenario = true
		setup(&Scenario{r})
	})
}

// Violation describes a failed invariant. Generated checks include the
// source location and expression.
type Violation = scheduler.Violation

// Symmetry treats permutations of interchangeable actors as one state. Use
// it only when swapping actors preserves all checks and results.
func Symmetry(o *Options) { o.Symmetry = true }

// PartialOrder prunes redundant interleavings of independent operations.
// Requires a value machine with complete access information.
func PartialOrder(o *Options) { o.PartialOrder = true }

// ExpectedStates reserves space in the visited table without limiting it.
func ExpectedStates(n int) Option { return func(o *Options) { o.ExpectedStates = n } }

// Eventually requires the condition to hold initially or after some step
// on every path. A native cycle requires a complete Run.State fingerprint.
func (s *Scenario) Eventually(ok func() bool) {
	if s.progress != nil || ok == nil {
		panic("schedtest: expected one eventual condition")
	}
	s.progress = ok
}

// Fatal ends the current path with an assertion failure.
func (a *Actor) Fatal(args ...any) { panic(Violation(strings.TrimSuffix(fmt.Sprintln(args...), "\n"))) }

// Fatalf ends the current path with a formatted assertion failure.
func (a *Actor) Fatalf(format string, args ...any) { panic(Violation(fmt.Sprintf(format, args...))) }

// Error stops at the first failed assertion, like Fatal.
func (a *Actor) Error(args ...any) { a.Fatal(args...) }

// Errorf stops at the first failed assertion, like Fatalf.
func (a *Actor) Errorf(format string, args ...any) { a.Fatalf(format, args...) }
