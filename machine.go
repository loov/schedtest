package schedtest

import (
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"
)

// Machine explores schedules by copying S, which holds the shared state and
// all actor frames. Use only booleans, integers, strings, structs and fixed
// arrays. Offer and Resume must depend only on their arguments.
type Machine[S comparable] struct {
	Initial S
	Actors  int
	// Offer returns a label and the number of choices. Zero means the
	// actor cannot run in this state.
	Offer func(S, int) (string, int)
	// Resume returns the state after one chosen operation.
	Resume func(S, Choice) S
	// Check runs after every transition, including visits to known states.
	Check func(S) error
	// Terminal checks for deadlock when no actor can run.
	Terminal func(S) error
	// Delay offers a positive clock advance after the actor choices.
	Delay func(S) time.Duration
	// Site locates a step in the source for failure reports.
	Site func(S, int) string
}

// Search explores m and fails t on the first error. By default it copies
// the state at each branch and skips states that compare equal. Steps
// counts transitions, so a shared prefix counts only once.
func (m Machine[S]) Search(t testing.TB, opts Options) Stats {
	t.Helper()
	stats, err := m.search(opts)
	if err != nil {
		t.Fatal(err)
	}
	return stats
}

type traversal[S comparable] struct {
	machine Machine[S]
	opts    Options
	stats   Stats
	seen    map[S]struct{}
	path    []Choice
	tracing bool
}

func (m Machine[S]) search(opts Options) (Stats, error) { return m.Explore(opts) }

// Explore runs the machine and returns a Failure instead of failing a test.
func (m Machine[S]) Explore(opts Options) (Stats, error) {
	if m.Actors < 0 || m.Offer == nil || m.Resume == nil {
		return Stats{}, fmt.Errorf("schedtest: invalid machine")
	}
	if err := checkValue(reflect.TypeFor[S]()); err != nil {
		return Stats{}, err
	}
	if opts.MaxSteps <= 0 {
		opts.MaxSteps = 1000
	}
	x := traversal[S]{machine: m, opts: opts, seen: make(map[S]struct{})}
	route, err := parseSchedule(opts.Schedule)
	if err != nil {
		return Stats{}, err
	}
	if route != nil {
		if len(route) > opts.MaxSteps {
			return Stats{}, fmt.Errorf("path longer than %d steps", opts.MaxSteps)
		}
		err = m.follow(route, &x.stats, &x.path, nil)
		x.finish()
	} else {
		err = x.walk()
	}
	x.stats.States = len(x.seen)
	if err != nil {
		if route == nil && !x.tracing {
			x.finish()
		}
		f := &Failure{Run: x.stats.Runs, Cause: err, Path: x.path, requested: route}
		m.diagnose(f, route == nil)
		return x.stats, f
	}
	return x.stats, nil
}

func (x *traversal[S]) walk() (err error) {
	defer catchPanic(&err)
	x.stats.Complete, err = x.visit(x.machine.Initial)
	return err
}

func (x *traversal[S]) finish() {
	x.stats.Runs++
	if x.opts.Trace != nil {
		x.tracing = true
		x.opts.Trace(slices.Clone(x.path))
		x.tracing = false
	}
}

// Leave the failing path intact for diagnostics. Returning false without
// an error means another branch exists beyond the caller's run limit.
func (x *traversal[S]) visit(state S) (bool, error) {
	leaf := true
	for actor := 0; actor <= x.machine.Actors; actor++ {
		var c Choice
		var count int
		if actor == x.machine.Actors {
			if x.machine.Delay == nil {
				break
			}
			d := x.machine.Delay(state)
			if d <= 0 {
				break
			}
			c = Choice{Actor: -1, Delay: d}
			count = 1
		} else {
			c.Actor = actor
			c.Label, count = x.machine.Offer(state, actor)
		}
		if count < 0 {
			return false, fmt.Errorf("negative variant count for actor %d", actor)
		}
		for v := range count {
			leaf = false
			if x.opts.MaxRuns > 0 && x.stats.Runs >= x.opts.MaxRuns {
				return false, nil
			}
			if len(x.path) >= x.opts.MaxSteps {
				return false, fmt.Errorf("path longer than %d steps", x.opts.MaxSteps)
			}
			c.Variant = v
			x.path = append(x.path, c)
			x.stats.Steps++
			next := x.machine.Resume(state, c)
			if check := x.machine.Check; check != nil {
				if err := check(next); err != nil {
					return false, err
				}
			}
			if _, known := x.seen[next]; known && !x.opts.Exhaustive {
				x.finish()
			} else {
				x.seen[next] = struct{}{}
				if complete, err := x.visit(next); !complete || err != nil {
					return false, err
				}
			}
			x.path = x.path[:len(x.path)-1]
		}
	}
	if leaf {
		if x.machine.Terminal != nil {
			if err := x.machine.Terminal(state); err != nil {
				return false, err
			}
		}
		x.finish()
	}
	return true, nil
}

// Comparable pointers and interfaces can share mutable data between
// branches. Reject them before copying the first snapshot.
func checkValue(t reflect.Type) error {
	switch t.Kind() {
	case reflect.Bool, reflect.String, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64, reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
	case reflect.Array:
		return checkValue(t.Elem())
	case reflect.Struct:
		for i := range t.NumField() {
			f := t.Field(i)
			if err := checkValue(f.Type); err != nil {
				return fmt.Errorf("%s: %w", f.Name, err)
			}
		}
	default:
		return fmt.Errorf("schedtest: unsupported snapshot type %s", t)
	}
	return nil
}
