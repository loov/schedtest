package modeltest

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

// The writer holds both locks, so either one protects the pair. The atomic
// between the writes exposes a torn pair even without SharedMemory.
const lockWorld = `package snapshotprogram

import ("sync"; "sync/atomic")
import "github.com/loov/schedtest"

//LINE
func Setup(s *schedtest.Scenario) {
	w := &world{}
	ACTORS
}

type world struct {
	mu sync.Mutex
	rw sync.RWMutex
	tick atomic.Int32
	x, y int
}

func (w *world) change() int {
	w.mu.Lock()
	w.rw.Lock()
	w.x++
	w.tick.Add(1)
	w.y++
	n := w.x
	w.rw.Unlock()
	w.mu.Unlock()
	return n
}

func (w *world) raw() int {
	if w.x != w.y { return -1 }
	return w.x
}
`

// lockReader writes a helper with either a deferred or an explicit unlock.
// Calling another reader inside it nests the locks.
func lockReader(g *snapshotProgram, name, lock, read string) {
	unlock := strings.Replace(lock, "Lock()", "Unlock()", 1)
	g.both("func (w *world) %s() int {", name)
	g.both("%s", lock)
	if g.rand.IntN(2) == 0 {
		g.both("defer %s\nreturn %s", unlock, read)
	} else {
		g.both("v := %s\n%s\nreturn v", read, unlock)
	}
	g.both("}")
}

func lockPrograms(seed int) (marked, plain, want string, group, split bool) {
	r := rand.New(rand.NewPCG(uint64(seed), 91))
	g := &snapshotProgram{rand: r}
	group = seed%2 == 0
	actors := `s.Go("a", func(*schedtest.Actor) { check(w) })
	s.Go("b", func(*schedtest.Actor) { w.change() })`
	if group {
		actors = `s.Group("a", 2, func(*schedtest.Actor) { check(w) })`
	}
	g.both("%s", strings.Replace(lockWorld, "ACTORS", actors, 1))
	rw := choose(r, []string{"w.rw.Lock()", "w.rw.RLock()"})
	lockReader(g, "left", "w.mu.Lock()", "w.raw()")
	lockReader(g, "right", rw, "w.raw()")
	lockReader(g, "nested", "w.mu.Lock()", "w.right()")

	read := choose(r, []string{"w.left()", "w.right()", "w.nested()"})
	test := read + " >= 0"
	before, after, own := "", "", ""
	want = "passes"
	switch seed % 12 {
	case 1:
		// Reverse the writer's order. Only the outer lock is real in
		// the directive version. Neither actor can yet have written x.
		before, after = rw+"; w.tick.Load()", strings.Replace(rw, "Lock()", "Unlock()", 1)
		test, want = "w.left() >= 0", "deadlock"
	case 2, 3:
		// Plain Go can see two different completed updates between
		// these calls. A directive retries the entire expression.
		test, want, split = "w.left() == w.right()", "assert", true
	case 4, 5:
		// A second update can finish between unlock and the check.
		before, test, want = "n := w.change(); _ = n", read+" == n", "assert"
	case 6, 7:
		// The plain reader must not lock recursively. Even RLock
		// could block behind a queued writer.
		own = choose(r, []string{"w.left()", "w.right()"})
		before = "w.mu.Lock()"
		if own == "w.right()" {
			before = rw
		}
		after = strings.Replace(before, "Lock()", "Unlock()", 1)
		test = own + " >= 0"
	}
	if group && want != "assert" || group && split {
		if r.IntN(2) == 0 {
			before = "w.change(); " + before
		} else {
			after += "\nw.change()"
		}
	}

	// Plain code also stops inside a nested read, at atomic and shared
	// loads, and between entry and return checks. The outer lock excludes
	// the writer in a nested read. Each other check accepts any complete
	// value, so those extra stops cannot change its outcome.
	g.both("func check(w *world) {")
	g.both("%s", before)
	open := choose(r, []string{"", "for range 2 {", "if w.tick.Load() <= 2 {", "func() {"})
	g.both("%s", open)
	kind := choose(r, []string{"assert", "snapshot", "requires", "ensures"})
	if strings.HasPrefix(before, "n :=") {
		kind = choose(r, []string{"assert", "snapshot"})
	}
	switch kind {
	case "assert":
		g.assert(test)
	case "snapshot":
		g.assert(g.snapshot(test))
	default:
		g.both("observe(w)")
	}
	switch open {
	case "":
	case "func() {":
		g.both("}()")
	default:
		g.both("}")
	}
	g.both("%s\n}", after)
	switch kind {
	case "requires":
		g.directive("requires "+test, "")
		g.both("func observe(w *world) {")
		fmt.Fprintf(&g.plain, "if !(%s) { panic(\"assert failed\") }\n", test)
		g.both("}")
	case "ensures":
		g.directive("ensures old("+test+") && ("+test+")", "")
		g.both("func observe(w *world) {")
		fmt.Fprintf(&g.plain, "old := %s\n", test)
		g.both("w.tick.Load()")
		fmt.Fprintf(&g.plain, "if !old || !(%s) { panic(\"assert failed\") }\n", test)
		g.both("}")
	}
	plain = g.plain.String()
	if own != "" {
		plain = strings.ReplaceAll(plain, own, "w.raw()")
	}
	return g.marked.String(), plain, want, group, split
}

// A contract wait is the counterpart of a deadlock in the plain program.
// A generic deadlock alone would not tell the user why the contract blocked.
func lockOutcome(err error) string {
	if err != nil && strings.Contains(err.Error(), "contract blocked at ") {
		return "wait"
	}
	return snapshotOutcome(err)
}

// TestDirectiveLocksRandom does the same for random programs. Each plain one has
// an outcome known in advance, so a mistake in the generator shows.
func TestDirectiveLocksRandom(t *testing.T) {
	for seed := range lockSeeds {
		marked, plain, want, group, split := lockPrograms(seed)
		for _, shared := range []bool{false, true} {
			t.Run(fmt.Sprintf("seed%d/shared%t", seed, shared), func(t *testing.T) {
				p := compileDirectives(t, shared, plain)
				m := compileDirectives(t, shared, marked)
				for _, opts := range []schedtest.Options{
					{}, {Reduction: schedtest.ReductionPartialOrder}, {Reduction: schedtest.ReductionDynamicOrder},
					{Reduction: schedtest.ReductionDPOR}, {Symmetry: true}, {Workers: 2},
				} {
					if opts.Symmetry && !group {
						continue
					}
					_, err := p.Explore(opts)
					if snapshotOutcome(err) != want {
						t.Fatalf("plain %+v: want %s, got %v\n%s", opts, want, err, plain)
					}
					_, err = m.Explore(opts)
					got := lockOutcome(err)
					if got == want && want != "deadlock" || got == "wait" && want == "deadlock" || split && got == "passes" {
						continue
					}
					t.Errorf("reduction %v symmetry %t workers %d: plain %s, directives %v\n%s", opts.Reduction, opts.Symmetry, opts.Workers, want, err, marked)
					break
				}
			})
		}
	}
}

// TestDirectiveLocksTable compares a directive with the same check in plain Go,
// which reads without the lock where its actor holds it.
func TestDirectiveLocksTable(t *testing.T) {
	directiveLocksTablePrograms(func(name string, shared bool, plain, marked, expected string, restart bool) {
		t.Run(name, func(t *testing.T) {
			run := func(src string) error {
				_, err := compileDirectives(t, shared, src).Explore(schedtest.Options{})
				return err
			}
			want := expected
			if want == "wait" {
				want = "deadlock"
			}
			if restart {
				want = "assert"
			}
			err := run(plain)
			got := snapshotOutcome(err)
			if err != nil && strings.Contains(err.Error(), "plain failed") {
				got = "assert"
			}
			if got != want {
				t.Fatalf("plain: want %s, got %v", want, err)
			}
			if err := run(marked); lockOutcome(err) != expected {
				t.Errorf("want %s, got %v", expected, err)
			}
		})
	})
}

func directiveLocksTablePrograms(yield func(name string, shared bool, plain, marked, expected string, restart bool)) {
	const (
		change = "w.mu.Lock(); w.n++; w.at.Add(1); w.k++; w.mu.Unlock()"
		write  = "w.rw.Lock(); w.n++; w.at.Add(1); w.k++; w.rw.Unlock()"
	)
	for _, tt := range []struct {
		name, first, act, check, change, want string
		plain                                 string // substitute when the actor already holds the lock
	}{
		{"half", "assert", "", "whole(w)", change, "passes", ""},
		{"unlock", "assert", "w.mu.Lock(); close(w.done); w.mu.Unlock()", "whole(w)",
			"<-w.done; w.mu.Lock(); w.n++; w.mu.Unlock()", "assert", ""},
		{"own", "assert", "w.mu.Lock(); defer w.mu.Unlock()", "whole(w)", change, "passes", "w.n == w.k"},
		{"queued writer", "assert", "w.rw.RLock(); defer w.rw.RUnlock(); close(w.done); w.at.Load()", "wholeRead(w)",
			"<-w.done; " + write, "passes", "w.n == w.k"},
		{"two readers", "assert", "<-w.done; defer close(w.hits)", "wholeRead(w)",
			"w.rw.RLock(); close(w.done); <-w.hits; w.rw.RUnlock()", "passes", ""},
		{"exclusive waits for reader", "assert", "<-w.done", "afterReader(w)",
			"w.rw.RLock(); close(w.done); w.at.Store(1); w.rw.RUnlock()", "passes", ""},
		{"cycle", "assert", "w.busy.Lock(); defer w.busy.Unlock(); close(w.done); <-w.hits", "whole(w)",
			"<-w.done; w.mu.Lock(); w.hits <- 1; w.busy.Lock(); w.busy.Unlock(); w.mu.Unlock()", "wait", ""},
		{"old", "old", "", "wholeRead(w)", write, "passes", ""},
		{"ensures", "ensures", "w.at.Load()", "wholeWrite(w)", write, "passes", ""},
		{"finished", "assert", "<-w.done", "whole(w)", "w.mu.Lock(); close(w.done)", "wait", ""},
		// The plain load can precede a change that the locked read sees.
		// The directive must repeat the load after waiting for mu.
		{"restart", "assert", "", "(w.at.Load() == 0) == whole(w)",
			"w.mu.Lock(); w.n++; w.at.Store(1); w.mu.Unlock()", "passes", ""},
	} {
		for _, shared := range []bool{false, true} {
			plain := tt.plain
			if plain == "" {
				plain = tt.check
			}
			const program = directiveProgram + `
func afterReader(w *world) bool { w.rw.Lock(); defer w.rw.Unlock(); return w.at.Load() == 1 }
`
			source := func(first string) string {
				return strings.NewReplacer("ACT", tt.act, "CHECK", tt.check, "PLAIN", plain, "CHANGE", tt.change, "FIRST", first+"(w)").Replace(program)
			}
			yield(fmt.Sprintf("%s/shared%t", tt.name, shared), shared, source("plain"), source(tt.first), tt.want, tt.name == "restart")
		}
	}
}

const lockSeeds = 24
