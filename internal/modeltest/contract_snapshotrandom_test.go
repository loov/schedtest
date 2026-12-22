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
// expression that reads the counter: a field, or the length of a channel, which
// is no step with SharedMemory either.
const snapshotWorld = `package snapshotprogram

import "sync"
import "github.com/loov/schedtest"

// Setup is on the line that it has in the file.
func Setup(s *schedtest.Scenario) {
	w, count := &world{}, make(chan int, 99)
	w.cond = sync.NewCond(&w.mu)
	ACTORS
}

type world struct {
	mu, other, pause sync.Mutex
	cond             *sync.Cond
	n                int
}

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
	field         bool // the counter is a field
	count         int
}

func (g *snapshotProgram) both(format string, args ...any) {
	fmt.Fprintf(&g.marked, format+"\n", args...)
	fmt.Fprintf(&g.plain, format+"\n", args...)
}

// snapshot declares a name for the value of x.
func (g *snapshotProgram) snapshot(x string) string {
	g.count++
	name := fmt.Sprintf("s%d", g.count)
	fmt.Fprintf(&g.marked, "//sched"+"test:snapshot %s = %s\n", name, x)
	fmt.Fprintf(&g.plain, "%s := %s\n", name, x)
	return name
}

func (g *snapshotProgram) assert(x string) {
	fmt.Fprintf(&g.marked, "//sched"+"test:assert %s\n", x)
	fmt.Fprintf(&g.plain, "if !(%s) { panic(\"assert failed\") }\n", x)
}

// check asserts something about a snapshot, which often does not hold for
// every schedule.
func (g *snapshotProgram) check(names []string) {
	x := choose(g.rand, names)
	g.assert(choose(g.rand, []string{
		x + " <= N", "N < " + x + "+4", x + " < 6", "N-" + x + " != 5", x + " <= " + choose(g.rand, names) + "+3", x + "%5 != 4",
	}))
}

// block writes statements. names are the snapshots in scope, and held says
// that the program holds mu.
func (g *snapshotProgram) block(size, depth int, names []string, held bool) {
	names = slices.Clip(names)
	from := len(names)
	for range 1 + g.rand.IntN(size) {
		inner := func(held bool) { g.block(2, depth+1, names, held) }
		switch k := g.rand.IntN(20); {
		case k < 5:
			x := "N"
			if len(names) > 0 && g.rand.IntN(3) == 0 {
				x = "N + " + choose(g.rand, names)
			}
			names = append(names, g.snapshot(x))
		case k < 9:
			g.both("ADD")
		case k < 12 && len(names) > 0:
			g.check(names)
		case k == 12:
			g.both("w.pause.Lock()\nw.pause.Unlock()")
		case depth > 1:
			g.both("ADD")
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
		case k == 18 && g.field:
			// A literal moves the variables that it captures to the heap,
			// where plain code makes steps with SharedMemory.
			g.both("use(func() {")
			inner(held)
			g.both("})")
		case k == 19 && g.field:
			g.both("for range seq {")
			inner(held)
			g.both("}")
		default:
			g.both("w.other.Lock()\nADD\nw.other.Unlock()")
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
	if !g.field {
		n, add = "len(count)", "count <- 1; w.cond.Broadcast()"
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
// both fail or neither does. With SharedMemory and a field, plain reads are
// steps and those of a directive are not. There the full search of the program
// with directives is what the other modes have to agree with.
func TestSnapshotRandom(t *testing.T) {
	for part := range 8 {
		t.Run(fmt.Sprint(part), func(t *testing.T) {
			t.Parallel()
			failed, passed := 0, 0
			for seed := range 6 {
				g := &snapshotProgram{rand: rand.New(rand.NewPCG(uint64(8*seed+part), 3)), shared: seed%3 > 0, field: seed%3 < 2}
				group := seed%2 == 0
				size := 5
				if g.shared && g.field {
					size = 3 // each plain access is a step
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
				for _, opts := range []schedtest.Options{
					{}, {Reduction: schedtest.ReductionPartialOrder}, {Reduction: schedtest.ReductionDynamicOrder}, {Reduction: schedtest.ReductionDPOR},
					{Symmetry: true}, {Workers: 2},
				} {
					if opts.Symmetry && !group {
						continue
					}
					got, gotErr := marked.Explore(opts)
					against, wantOpts := plain, opts
					if g.shared && g.field {
						against, wantOpts = marked, schedtest.Options{}
					}
					want, wantErr := against.Explore(wantOpts)
					name := fmt.Sprintf("seed %d shared %t field %t reduction %v symmetry %t workers %d", 8*seed+part, g.shared, g.field, opts.Reduction, opts.Symmetry, opts.Workers)
					for _, err := range []error{gotErr, wantErr} {
						if snapshotOutcome(err) == "" {
							t.Fatalf("%s: %v\n%s", name, err, g.marked.String())
						}
					}
					if snapshotOutcome(gotErr) != snapshotOutcome(wantErr) {
						t.Errorf("%s: got %v, want %v\n%s", name, gotErr, wantErr, g.marked.String())
						break
					}
					if gotErr != nil {
						failed++
					} else {
						passed++
					}
					if opts.Workers > 1 && gotErr != nil || g.shared && g.field {
						continue // the workers race to a failure
					}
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
