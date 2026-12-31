package modeltest

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/modeltest/testdata/snapshotprogram"
	"github.com/loov/schedtest/machine"
)

// snapshotWorld declares what the random programs share. N stands for the
// expression that reads the counter: a field, an atomic, or the length of a
// channel, which is no step with SharedMemory either.
const snapshotWorld = `package snapshotprogram

import ("context"; "sync"; "sync/atomic")
import "github.com/loov/schedtest"

// Keep both declarations on their lines in the file.
func Setup(s *schedtest.Scenario) { run(s) }

// The crosscheck expects a Fault only from this version.
func SetupPlain(s *schedtest.Scenario) { run(s) }

func run(s *schedtest.Scenario) {
	w, count := &world{slots: make([]int, 2)}, make(chan int, 99)
	w.cond = sync.NewCond(&w.mu)
	_, w.cancel = context.WithCancel(context.Background())
	ACTORS
}

type world struct {
	mu, other, pause sync.Mutex
	cond             *sync.Cond
	group            sync.WaitGroup
	cancel           func()
	at               atomic.Int32
	n                int
	slots            []int
}

type worker int

func use(f func()) { f() }
func seq(yield func(int) bool) { _ = yield(1) && yield(2) }

var _, _ = use, seq
`

// snapshotProgram writes one program twice: with directives, and with plain
// variables and panics in their place. Neither uses its actor, which would
// tell the members of a group apart.
type snapshotProgram struct {
	rand          *rand.Rand
	marked, plain strings.Builder
	shared        bool // with SharedMemory
	counter       string
	lanes         bool // each actor has a slot
	acts          bool // the program has an operation that a read before it can split
	guard         bool // the program adds only while it holds mu
	count         int
	// calls holds functions with a requires and an ensures.
	calls []snapshotCall
}

// snapshotCall declares a function in both programs.
type snapshotCall struct{ marked, plain string }

func (g *snapshotProgram) both(format string, args ...any) {
	fmt.Fprintf(&g.marked, format+"\n", args...)
	fmt.Fprintf(&g.plain, format+"\n", args...)
}

// directive writes one with plain code in its place.
func (g *snapshotProgram) directive(directive, plain string) {
	g.marked.WriteString("//sched" + "test:" + directive + "\n")
	g.plain.WriteString(plain + "\n")
}

// snapshot declares a name for the value of x.
func (g *snapshotProgram) snapshot(x string) string {
	g.count++
	name := fmt.Sprintf("s%d", g.count)
	g.directive(fmt.Sprintf("snapshot %s = %s", name, x), fmt.Sprintf("%s := %s", name, x))
	return name
}

func (g *snapshotProgram) assert(x string) {
	g.directive("assert "+x, fmt.Sprintf("if !(%s) { panic(\"assert failed\") }", x))
}

// check asserts something about a snapshot, which often does not hold for
// every schedule.
func (g *snapshotProgram) check(names []string) {
	x := choose(g.rand, names)
	g.assert(choose(g.rand, []string{
		x + " <= N", "N < " + x + "+4", x + " < 6", "N-" + x + " != 5", x + " <= " + choose(g.rand, names) + "+3", x + "%5 != 4", x + " == N", x + " == N", x + " == N",
	}))
}

func (g *snapshotProgram) add(held bool) {
	if g.guard && !held {
		g.both("w.mu.Lock()\nADD\nw.mu.Unlock()")
	} else {
		g.both("ADD")
	}
}

// call calls a new function with a requires and an ensures that has an old.
// The plain one checks the same in its body and in a deferred call with
// arguments, since a literal would move what it captures to the heap.
func (g *snapshotProgram) call(held bool) {
	name := fmt.Sprintf("call%d", len(g.calls))
	body := choose(g.rand, []string{"ADD", "defer func() { ADD }()", "close(make(chan int))", "w.cancel()", ""})
	if g.guard && !held && strings.Contains(body, "ADD") || !held && g.rand.IntN(2) == 0 {
		if g.counter == "field" {
			// Keep mu across the ensures. Calling bump would release
			// it before the check reads the guarded counter.
			g.both("w.mu.Lock()")
			defer g.both("w.mu.Unlock()")
			body = choose(g.rand, []string{"ADD", "defer func() { ADD }()"})
		} else {
			body = choose(g.rand, []string{"bump(w, count, id)", "defer bump(w, count, id)"})
		}
	}
	requires := choose(g.rand, []string{"N >= 0", "N != 1", "N < 4"})
	ensures := choose(g.rand, []string{"N >= BEFORE", "N <= BEFORE+1", "N <= BEFORE+1", "N != BEFORE+2"})
	head := fmt.Sprintf("func %s(w *world, count chan int, id worker) {\n", name)
	g.calls = append(g.calls, snapshotCall{
		marked: "//sched" + "test:requires " + requires + "\n//sched" + "test:ensures " + strings.ReplaceAll(ensures, "BEFORE", "old(N)") + "\n" + head + body + "\n}\n",
		plain: head + "if !(" + requires + ") { panic(\"assert failed\") }\ndefer " + name + "ensures(w, count, id, N)\n" + body + "\n}\n" +
			"func " + name + "ensures(w *world, count chan int, id worker, before int) { if !(" + strings.ReplaceAll(ensures, "BEFORE", "before") + ") { panic(\"assert failed\") } }\n",
	})
	g.acts = true // the plain check of a requires is an act
	g.both("%s(w, count, id)", name)
}

// block writes statements. names are the snapshots in scope, and held says
// that the program holds mu.
func (g *snapshotProgram) block(size, depth int, names []string, held bool) {
	names = slices.Clip(names)
	from := len(names)
	for range 1 + g.rand.IntN(size) {
		inner := func(held bool) { g.block(2, depth+1, names, held) }
		switch k := g.rand.IntN(27); {
		case k < 5:
			x := "N"
			if len(names) > 0 && g.rand.IntN(3) == 0 {
				x = "N + " + choose(g.rand, names)
			}
			names = append(names, g.snapshot(x))
		case k < 9:
			g.add(held)
		case k < 12 && len(names) > 0:
			g.check(names)
		case k > 23:
			g.call(held)
		case k > 20:
			g.acts = true
			names = append(names, g.snapshot("N"))
			g.both("%s", choose(g.rand, []string{"close(make(chan int))", "w.cancel()", "w.cond.Broadcast()", "w.group.Add(1)"}))
			g.assert(names[len(names)-1] + " == N")
		case k == 20 && !held:
			g.both("w.mu.Lock()")
			names = append(names, g.snapshot("N"))
			g.both("w.mu.Unlock()")
			g.assert(names[len(names)-1] + " == N")
		case k == 12:
			g.both("w.pause.Lock()\nw.pause.Unlock()")
		case depth > 1:
			g.add(held)
		case k == 13 && !held:
			g.both("w.mu.Lock()")
			inner(true)
			g.both("w.mu.Unlock()")
		case k == 14 && held:
			// Someone who adds has to come later.
			g.both("for N < 1 { w.cond.Wait() }")
		case k == 15:
			g.both("if N%%2 == 0 {")
			inner(held)
			g.both("} else {")
			inner(held)
			g.both("}")
		case k == 16:
			g.both("for range 2 {")
			inner(held)
			g.both("}")
		case k == 17:
			g.both("switch N {\ncase 0, 1:")
			inner(held)
			g.both("case 2:")
			inner(held)
			g.both("}")
		case k == 18 && g.counter != "length":
			// A literal moves the variables that it captures to the heap,
			// where plain code makes steps with SharedMemory.
			g.both("use(func() {")
			inner(held)
			g.both("})")
		case k == 19 && g.counter != "length":
			g.both("for range seq {")
			inner(held)
			g.both("}")
		default:
			if g.guard && !held {
				g.add(held) // mu inside other could deadlock
			} else {
				g.both("w.other.Lock()\nADD\nw.other.Unlock()")
			}
		}
	}
	// Go wants a use of each variable.
	for _, name := range names[from:] {
		g.assert(name + " >= 0")
	}
}

// configs generates the directive and plain programs from the same seed.
func (g *snapshotProgram) configs(group bool) (marked, plain schedtest.ModelConfig) {
	actors := `s.Go("a", func(*schedtest.Actor) { f0(w, count, 0) }); s.Go("b", func(*schedtest.Actor) { f1(w, count, 1) })`
	if group {
		actors = `s.Group("a", 2, func(*schedtest.Actor) { f0(w, count, 0) })`
	}
	if g.lanes {
		actors = `for id := range worker(2) { s.Go("a", func(*schedtest.Actor) { f0(w, count, id) }) }
	s.Lanes(0, w.slots)`
	}
	n, add := "w.n", "w.n++; w.cond.Broadcast()"
	switch g.counter {
	case "length":
		n, add = "len(count)", "count <- 1; w.cond.Broadcast()"
	case "atomic":
		n, add = "int(w.at.Load())", "w.at.Add(1); w.cond.Broadcast()"
	}
	if g.lanes {
		add = "w.slots[id]++; " + add
	}
	directives, variables := g.marked.String(), g.plain.String()
	for _, c := range g.calls {
		directives, variables = directives+c.marked, variables+c.plain
	}
	const bump = "func bump(w *world, count chan int, id worker) {\nw.mu.Lock()\nADD\nw.mu.Unlock()\n}\nvar _ = bump\n"
	config := func(body string) schedtest.ModelConfig {
		text := strings.Replace(snapshotWorld, "ACTORS", actors, 1) + strings.NewReplacer("ADD", add, "N", n).Replace(body)
		return schedtest.ModelConfig{SharedMemory: g.shared, Overlay: map[string][]byte{"program.go": []byte(text)}}
	}
	return config(directives + bump), config(variables + bump)
}

func choose[T any](r *rand.Rand, list []T) T { return list[r.IntN(len(list))] }

// TestSnapshotRandom compares random programs with directives and the same
// ones with plain variables. Both visit as many states in every mode, and
// both fail or neither does.
//
// Plain code has a switch point before it reads an atomic or, with
// SharedMemory, a field. A directive has it only where the step has done
// something before, and an assert is no act as a plain read is. So the
// directives take fewer steps then, but fail alike.
func TestSnapshotRandom(t *testing.T) {
	for part := range snapshotParts {
		t.Run(fmt.Sprint(part), func(t *testing.T) {
			t.Parallel()
			failed, passed, merged := 0, 0, 0
			for i, mode := range snapshotModes {
				seed := len(snapshotModes)*part + i
				g, group, steps := randomSnapshot(part, i)
				markedCfg, plainCfg := g.configs(group)
				marked, err := markedCfg.Compile(snapshotprogram.Setup)
				if err != nil {
					t.Fatalf("%v\n%s", err, g.marked.String())
				}
				plain, err := plainCfg.Compile(snapshotprogram.SetupPlain)
				if err != nil {
					t.Fatalf("%v\n%s", err, g.marked.String())
				}
				more, plainErr := plain.Explore(schedtest.Options{})
				less, fullErr := marked.Explore(schedtest.Options{})
				if (steps || g.acts) && plainErr == nil && less.States > more.States {
					t.Errorf("seed %d %+v: directives visit %d states, plain variables %d\n%s", seed, mode, less.States, more.States, g.marked.String())
				}
				for _, opts := range []schedtest.Options{
					{}, {Reduction: schedtest.ReductionPartialOrder}, {Reduction: schedtest.ReductionDynamicOrder}, {Reduction: schedtest.ReductionDPOR},
					{Symmetry: true}, {Workers: 2},
				} {
					if opts.Symmetry && !group {
						continue
					}
					got, gotErr := less, fullErr
					want, wantErr := more, plainErr
					if opts.Symmetry || opts.Workers > 1 || opts.Reduction != 0 {
						got, gotErr = marked.Explore(opts)
						want, wantErr = plain.Explore(opts)
					}
					name := fmt.Sprintf("seed %d %+v reduction %v symmetry %t workers %d", seed, mode, opts.Reduction, opts.Symmetry, opts.Workers)
					if e := checkSnapshotSearch(marked, got, gotErr, fullErr, opts.Workers); e != nil {
						t.Fatalf("%s marked: %v\n%s", name, e, g.marked.String())
					}
					if e := checkSnapshotSearch(plain, want, wantErr, plainErr, opts.Workers); e != nil {
						t.Fatalf("%s plain: %v\n%s", name, e, g.plain.String())
					}
					for _, err := range []error{gotErr, wantErr} {
						if snapshotOutcome(err) == "" {
							t.Fatalf("%s: %v\n%s", name, err, g.marked.String())
						}
					}
					if snapshotOutcome(gotErr) != snapshotOutcome(wantErr) {
						t.Errorf("%s: got %v, want %v\n%s", name, gotErr, wantErr, g.marked.String())
						break
					}
					if opts.Symmetry && mode.lanes && got.States < less.States {
						merged++
					}
					if gotErr != nil {
						failed++
					} else {
						passed++
					}
					if opts.Workers > 1 && gotErr != nil || steps || g.counter == "length" && g.acts {
						continue // the workers race to a failure
					}
					if got.States != want.States || got.Steps != want.Steps && opts.Workers <= 1 {
						t.Errorf("%s: directives visit %d states in %d steps, plain variables %d in %d, error %v\n%s", name, got.States, got.Steps, want.States, want.Steps, gotErr, g.marked.String())
						break
					}
				}
			}
			t.Log(failed, "searches fail and", passed, "pass,", merged, "merge lanes")
		})
	}
}

func checkSnapshotSearch(m explorable, stats schedtest.Stats, err, want error, workers int) error {
	// Two workers can stop at different assertion sites. Require both
	// schedules to reproduce their own failure on the same machine.
	if workers > 1 && snapshotOutcome(err) == "assert" && snapshotOutcome(want) == "assert" {
		// Marked code uses violations and plain code panics. Never
		// interchange the two within the same machine.
		if errors.As(err, new(schedtest.Violation)) != errors.As(want, new(schedtest.Violation)) {
			return fmt.Errorf("got %v, want %v", err, want)
		}
		if e := checkSearch(m, stats, want, want); e != nil {
			return e
		}
		return checkSearch(m, stats, err, err)
	}
	return checkSearch(m, stats, err, want)
}

// snapshotOutcome names what a search returned. It is empty for an error that
// the programs should not cause.
func snapshotOutcome(err error) string {
	switch {
	case err == nil:
		return "passes"
	case errors.As(err, new(schedtest.Deadlock)):
		return "deadlock"
	case strings.Contains(err.Error(), "assert failed"), strings.Contains(err.Error(), "requires failed"), strings.Contains(err.Error(), "ensures failed"):
		return "assert"
	}
	return ""
}

const snapshotParts = 8

var snapshotModes = []struct {
	counter       string
	shared, lanes bool
}{
	{"field", false, false}, {"field", true, false}, {"field", true, true}, {"length", true, false}, {"length", false, false}, {"length", false, true},
	{"atomic", false, false}, {"atomic", true, true},
}

func randomSnapshot(part, i int) (*snapshotProgram, bool, bool) {
	mode := snapshotModes[i]
	seed := len(snapshotModes)*part + i
	g := &snapshotProgram{rand: rand.New(rand.NewPCG(uint64(seed), 10)), counter: mode.counter, shared: mode.shared, lanes: mode.lanes, guard: mode.counter == "atomic" || i == 2}
	group := (part+i)%2 == 0 || mode.lanes
	steps := g.counter == "atomic" || g.counter == "field" && g.shared // each plain access is one
	size := 5
	if steps {
		size = 3
	}
	for i := range 2 {
		g.both("func f%d(w *world, count chan int, id worker) {", i)
		g.block(size, 0, nil, false)
		g.both("}")
	}
	return g, group, steps
}

// TestSnapshotWorkers races two different assertion sites deterministically
// by replaying the schedule on which each one wins.
func TestSnapshotWorkers(t *testing.T) {
	m := machine.Machine[schedtest.ModelState]{
		Actors: 2,
		Offer:  func(schedtest.ModelState, int) (string, int) { return "step", 1 },
		Resume: func(s schedtest.ModelState, c schedtest.Choice) schedtest.ModelState {
			return schedtest.ModelState(c.Actor + 1)
		},
		Check: func(s schedtest.ModelState) error {
			if s != 0 {
				return schedtest.Violation(fmt.Sprintf("assert failed at program.go:%d", s))
			}
			return nil
		},
	}
	_, first := m.Explore(schedtest.Options{Schedule: "0"})
	stats, second := m.Explore(schedtest.Options{Schedule: "1"})
	if first == nil || second == nil {
		t.Fatalf("missing assertions: %v, %v", first, second)
	}
	if err := checkSnapshotSearch(m, stats, second, first, 1); err == nil {
		t.Error("accepted a different serial result")
	}
	if err := checkSnapshotSearch(m, stats, second, first, 2); err != nil {
		t.Error(err)
	}
	for _, cause := range []error{
		schedtest.Violation("assert failed at program.go:3"),
		schedtest.Deadlock(0),
		schedtest.Limitation("assert failed at program.go:2"),
	} {
		bad := &schedtest.Failure{Cause: cause, Path: []schedtest.Choice{{Actor: 1}}}
		if err := checkSnapshotSearch(m, stats, bad, first, 2); err == nil {
			t.Errorf("accepted %v", bad)
		}
	}
}
