// Package fixturetest compares specialized machines with managed searches.
package fixturetest

import (
	"go/token"
	"os"
	"reflect"
	"runtime"
	"strings"
	"testing"

	st "github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/fixturetest/fixtureargs"
)

// Expected counts distinct states, transitions, merged runs and exhaustive
// paths. Zero Paths restricts comparisons to the reachable graph. Extra
// counts managed states merged by the specialized layout.
type Expected = fixtureargs.Graph

type Setup = func(*st.Scenario)

type key struct {
	pc     uintptr
	shared bool
}

type frameCheck struct {
	name  string
	check func(*testing.T, Expected, bool)
}

type fixture struct {
	frames    []frameCheck
	check     func(*testing.T, Expected, bool)
	lanes     func(*testing.T, Partition)
	replay    func(*testing.T, fixtureargs.Replay)
	rejection string
	pos       token.Position
}

// Generated init functions populate the table before any test runs.
var fixtures = map[key]fixture{}

func identify(setup any, shared bool) key {
	return key{reflect.ValueOf(setup).Pointer(), shared}
}

func register(k key, f fixture) {
	if _, ok := fixtures[k]; ok {
		panic("duplicate fixture for " + runtime.FuncForPC(k.pc).Name())
	}
	fixtures[k] = f
}

func lookup(t *testing.T, k key) fixture {
	t.Helper()
	f, ok := fixtures[k]
	if !ok {
		t.Fatalf("no compiled fixture for %s (shared=%t)", runtime.FuncForPC(k.pc).Name(), k.shared)
	}
	return f
}

func Graph(t *testing.T, setup Setup, want Expected) {
	t.Helper()
	graph(t, setup, false, want)
}

func SharedGraph(t *testing.T, setup Setup, want Expected) {
	t.Helper()
	graph(t, setup, true, want)
}

func graph(t *testing.T, setup Setup, shared bool, want Expected) {
	t.Helper()
	run(t, setup, shared, func(t *testing.T, f fixture) { f.check(t, want, false) })
}

// CompareFrames checks each requested frame layout and the inline
// expansion against the same graph and independent managed frames.
// Set SCHEDTEST_STUDY_ALLOCS to measure both layouts on every edge.
func CompareFrames(t *testing.T, setup Setup, want Expected) {
	t.Helper()
	run(t, setup, false, func(t *testing.T, f fixture) {
		if len(f.frames) == 0 {
			t.Fatal("CompareFrames requires fixturetest.Frame in TestMain")
		}
		measure := os.Getenv("SCHEDTEST_STUDY_ALLOCS") != ""
		t.Run("inline", func(t *testing.T) { f.check(t, want, measure) })
		for _, frame := range f.frames {
			t.Run("frame/"+frame.name, func(t *testing.T) { frame.check(t, want, measure) })
		}
	})
}

// Partition checks the graph before and after symmetry reduction.
// Set RejectedSwap to -1 for a valid symmetry. A nonzero Runs count
// requests the ordinary graph check as well.
type Partition struct {
	States, Steps, Reduced, Edges int
	Runs, Paths                   int
	RejectedSwap                  int
	DropLiteral                   bool
}

func LaneGraph(t *testing.T, setup Setup, want Partition) {
	t.Helper()
	run(t, setup, false, func(t *testing.T, f fixture) {
		if f.lanes == nil {
			t.Fatal("LaneGraph requires fixturetest.WithLanes()")
		}
		f.lanes(t, want)
	})
}

func LaneReplay(t *testing.T, setup Setup, schedules ...string) {
	t.Helper()
	run(t, setup, false, func(t *testing.T, f fixture) {
		if f.replay == nil {
			t.Fatal("LaneReplay requires fixturetest.WithLanes()")
		}
		f.replay(t, fixtureargs.Replay{Schedules: schedules})
	})
}

func run(t *testing.T, setup Setup, shared bool, check func(*testing.T, fixture)) {
	t.Helper()
	k := identify(setup, shared)
	name := runtime.FuncForPC(k.pc).Name()
	name = name[strings.LastIndexByte(name, '.')+1:]
	if shared {
		name += "/shared"
	}
	t.Run(name, func(t *testing.T) {
		f := lookup(t, k)
		if f.check == nil {
			t.Fatal(f.rejection)
		}
		check(t, f)
	})
}

// RequireFixed checks that each setup has a specialized layout without
// running it. Some fixtures intentionally contain unbounded loops.
func RequireFixed(t *testing.T, setups ...Setup) {
	t.Helper()
	for _, setup := range setups {
		k := identify(setup, false)
		if f := lookup(t, k); f.check == nil {
			t.Errorf("%s: %s", runtime.FuncForPC(k.pc).Name(), f.rejection)
		}
	}
}

// Reject requires the compiler to have attempted specialization.
func Reject(t *testing.T, setup Setup) string {
	t.Helper()
	return reject(t, identify(setup, false)).rejection
}

func reject(t *testing.T, k key) fixture {
	t.Helper()
	f := lookup(t, k)
	if f.rejection == "" {
		t.Fatalf("unexpected fixed layout for %s (shared=%t)", runtime.FuncForPC(k.pc).Name(), k.shared)
	}
	return f
}
