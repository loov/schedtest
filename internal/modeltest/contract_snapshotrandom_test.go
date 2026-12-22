package modeltest

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/modeltest/testdata/snapshotprogram"
)

// snapshotWorld declares what the random programs share. N stands for the
// expression that reads the counter: a field, an atomic, or the length of a
// channel, which is no step with SharedMemory either.
const snapshotWorld = `package snapshotprogram

import ("context"; "runtime"; "sync"; "sync/atomic")
import "github.com/loov/schedtest"

// Setup is on the line that it has in the file.
func Setup(s *schedtest.Scenario) {
	w, count := &world{}, make(chan int, 99)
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
}

func use(f func()) { f() }
func seq(yield func(int) bool) { _ = yield(1) && yield(2) }

var _, _, _ = use, seq, runtime.Gosched
`

// snapshotProgram writes one program twice: with directives, and with plain
// variables and panics in their place. Neither uses its actor, which would
// tell the members of a group apart.
type snapshotProgram struct {
	rand          *rand.Rand
	marked, plain strings.Builder
	shared        bool // with SharedMemory
	counter       string
	// stops puts a switch point before each directive, where plain code has
	// one for reading a field.
	stops bool
	acts  bool // the program has an operation that a read before it can split
	guard bool // the program adds only while it holds mu
	count int
}

func (g *snapshotProgram) both(format string, args ...any) {
	fmt.Fprintf(&g.marked, format+"\n", args...)
	fmt.Fprintf(&g.plain, format+"\n", args...)
}

// directive writes one with plain code in its place.
func (g *snapshotProgram) directive(directive, plain string) {
	if g.stops {
		g.marked.WriteString("runtime.Gosched()\n")
	}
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

// block writes statements. names are the snapshots in scope, and held says
// that the program holds mu.
func (g *snapshotProgram) block(size, depth int, names []string, held bool) {
	names = slices.Clip(names)
	from := len(names)
	for range 1 + g.rand.IntN(size) {
		inner := func(held bool) { g.block(2, depth+1, names, held) }
		switch k := g.rand.IntN(24); {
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

// machines compiles both programs. group runs the first function in two
// interchangeable actors, and otherwise two functions run.
func (g *snapshotProgram) machines(group bool) (marked, plain schedtest.Machine[schedtest.ModelState], err error) {
	actors := `s.Go("a", func(*schedtest.Actor) { f0(w, count) }); s.Go("b", func(*schedtest.Actor) { f1(w, count) })`
	if group {
		actors = `s.Group("a", 2, func(*schedtest.Actor) { f0(w, count) })`
	}
	n, add := "w.n", "w.n++; w.cond.Broadcast()"
	switch g.counter {
	case "length":
		n, add = "len(count)", "count <- 1; w.cond.Broadcast()"
	case "atomic":
		n, add = "int(w.at.Load())", "w.at.Add(1); w.cond.Broadcast()"
	}
	compile := func(body string) (schedtest.Machine[schedtest.ModelState], error) {
		text := strings.Replace(snapshotWorld, "ACTORS", actors, 1) + strings.NewReplacer("ADD", add, "N", n).Replace(body)
		return schedtest.ModelConfig{SharedMemory: g.shared, Overlay: map[string][]byte{"program.go": []byte(text)}}.Compile(snapshotprogram.Setup)
	}
	if marked, err = compile(g.marked.String()); err == nil {
		plain, err = compile(g.plain.String())
	}
	return marked, plain, err
}

func choose[T any](r *rand.Rand, list []T) T { return list[r.IntN(len(list))] }

// TestSnapshotRandom compares random programs with directives and the same
// ones with plain variables. Both visit as many states in every mode, and
// both fail or neither does.
//
// With SharedMemory, plain code has a switch point before it reads a field, and
// a directive has none. So those programs get one before each directive and
// only have to fail alike. Without it a directive can miss a failure, but not
// find one that the plain program does not have. There the full search is what
// the other modes have to agree with.
//
// Plain code also has a switch point before it reads an atomic. A directive has
// it only where the step has done something before, and an assert is no act as
// a plain read is. So the directives take fewer steps then, but fail alike.
func TestSnapshotRandom(t *testing.T) {
	modes := []struct {
		counter       string
		shared, stops bool
	}{
		{"field", false, false}, {"field", true, false}, {"field", true, true}, {"length", true, false}, {"length", false, false}, {"length", false, false},
		{"atomic", false, false}, {"atomic", true, false},
	}
	for part := range 8 {
		t.Run(fmt.Sprint(part), func(t *testing.T) {
			t.Parallel()
			failed, passed := 0, 0
			for i, mode := range modes {
				seed := len(modes)*part + i
				g := &snapshotProgram{rand: rand.New(rand.NewPCG(uint64(seed), 7)), counter: mode.counter, shared: mode.shared, stops: mode.stops, guard: mode.counter == "atomic"}
				group := (part+i)%2 == 0
				steps := g.counter == "atomic" || g.counter == "field" && g.shared // each plain access is one
				size := 5
				if steps {
					size = 3
				}
				for i := range 2 {
					g.both("func f%d(w *world, count chan int) {", i)
					g.block(size, 0, nil, false)
					g.both("}")
				}
				marked, plain, err := g.machines(group)
				if err != nil {
					t.Fatalf("%v\n%s", err, g.marked.String())
				}
				more, plainErr := plain.Explore(schedtest.Options{})
				less, fullErr := marked.Explore(schedtest.Options{})
				if g.counter != "field" && plainErr == nil && less.States > more.States {
					t.Errorf("seed %d %+v: directives visit %d states, plain variables %d\n%s", seed, mode, less.States, more.States, g.marked.String())
				}
				if found, want := snapshotOutcome(fullErr), snapshotOutcome(plainErr); found != want && (g.stops || g.counter != "field" || !g.shared || found != "passes") {
					t.Errorf("seed %d %+v: got %v, want %v\n%s", seed, mode, fullErr, plainErr, g.marked.String())
				}
				for _, opts := range []schedtest.Options{
					{}, {Reduction: schedtest.ReductionPartialOrder}, {Reduction: schedtest.ReductionDynamicOrder}, {Reduction: schedtest.ReductionDPOR},
					{Symmetry: true}, {Workers: 2},
				} {
					if opts.Symmetry && !group {
						continue
					}
					got, gotErr := marked.Explore(opts)
					name := fmt.Sprintf("seed %d %+v reduction %v symmetry %t workers %d", seed, mode, opts.Reduction, opts.Symmetry, opts.Workers)
					for _, err := range []error{gotErr, plainErr} {
						if snapshotOutcome(err) == "" {
							t.Fatalf("%s: %v\n%s", name, err, g.marked.String())
						}
					}
					if snapshotOutcome(gotErr) != snapshotOutcome(fullErr) {
						t.Errorf("%s: got %v, want %v\n%s", name, gotErr, fullErr, g.marked.String())
						break
					}
					if gotErr != nil {
						failed++
					} else {
						passed++
					}
					if opts.Workers > 1 && gotErr != nil || steps || g.counter == "length" && g.acts {
						continue // the workers race to a failure
					}
					want, _ := plain.Explore(opts)
					if got.States != want.States || got.Steps != want.Steps && opts.Workers <= 1 {
						t.Errorf("%s: directives visit %d states in %d steps, plain variables %d in %d, error %v\n%s", name, got.States, got.Steps, want.States, want.Steps, gotErr, g.marked.String())
						break
					}
				}
			}
			t.Log(failed, "searches fail and", passed, "pass")
		})
	}
}

// snapshotOutcome names what a search returned. It is empty for an error that
// the programs should not cause.
func snapshotOutcome(err error) string {
	switch {
	case err == nil:
		return "passes"
	case strings.Contains(err.Error(), "assert failed"):
		return "assert"
	case strings.Contains(err.Error(), "deadlock"):
		return "deadlock"
	}
	return ""
}
