package modeltest

import (
	"fmt"
	"strings"
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/modeltest/testdata/snapshotprogram"
)

// waitProgram runs A and B in two actors, whose directives call helpers that
// take locks.
const waitProgram = `package snapshotprogram

import "sync"
import "github.com/loov/schedtest"

type world struct {
	mu, other sync.Mutex
	rw        sync.RWMutex
	n, k      int
	done      chan int
}

func (w *world) add() { w.mu.Lock(); w.n++; w.k++; w.mu.Unlock() }
func (w *world) addRW() { w.rw.Lock(); w.n++; w.k++; w.rw.Unlock() }
func (w *world) count() int { w.mu.Lock(); defer w.mu.Unlock(); return w.n }
func (w *world) whole() bool { w.mu.Lock(); defer w.mu.Unlock(); return w.n == w.k }
func (w *world) wholeR() bool { w.rw.RLock(); defer w.rw.RUnlock(); return w.n == w.k }
func (w *world) wholeW() bool { w.rw.Lock(); defer w.rw.Unlock(); return w.n == w.k }
func (w *world) both() bool { return w.whole() && w.wholeR() }
func stop() { var mu sync.Mutex; mu.Lock(); mu.Unlock() }
func (w *world) free() bool { w.other.Lock(); w.other.Unlock(); return true }

//schedtest:requires w.whole()
//schedtest:ensures w.whole() && w.count() >= old(w.count())
func (w *world) checked() {}

//LINE
func Setup(s *schedtest.Scenario) {
	w := &world{done: make(chan int)}
	s.Go("a", func(*schedtest.Actor) {
		A
	})
	s.Go("b", func(*schedtest.Actor) {
		B
	})
}
`

// TestDirectiveWaits checks what a directive does at a lock: it waits for
// another actor, sees what that one did, and ignores the locks of its own.
func TestDirectiveWaits(t *testing.T) {
	directiveWaitsPrograms(func(name string, shared bool, program string, want string) {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := compileDirectives(t, shared, program)

			for _, opts := range []schedtest.Options{{}, {Verify: true}, {Reduction: schedtest.ReductionPartialOrder}, {Reduction: schedtest.ReductionDynamicOrder}, {Reduction: schedtest.ReductionDPOR}, {Workers: 2}} {
				_, err := m.Explore(opts)
				if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
					t.Errorf("reduction %v verify %t: want %q, got %v", opts.Reduction, opts.Verify, want, err)
				}
			}
		})
	})
}

func directiveWaitsPrograms(yield func(name string, shared bool, program string, want string)) {
	const check = "\n//schedtest:assert "
	for _, tt := range []struct{ name, a, b, want string }{
		{"half changed", check + "w.whole()", "w.add()", ""},
		{"half changed before", "w.done = nil" + check + "w.whole()", "w.add(); w.add()", ""},
		{"read", check + "w.wholeR()", "w.addRW()", ""},
		{"write", check + "w.wholeW()", "w.addRW()", ""},
		{"two locks", check + "w.both()", "w.mu.Lock(); w.rw.Lock(); w.n++; w.k++; w.rw.Unlock(); w.mu.Unlock()", ""},
		{"contract", "w.checked()", "w.add()", ""},
		{"after unlock", "w.add()" + check + "w.count() == 1", "w.add()", "assert failed"},
		{"snapshot", "\n//schedtest:snapshot n = w.count()\nw.done = nil" + check + "w.count() == n", "w.add()", "assert failed"},
		{"own", "w.mu.Lock()" + check + "w.whole()\nw.n++; w.k++" + check + "w.count() >= 1\nw.mu.Unlock()", "w.add()", ""},
		{"own half", "w.mu.Lock(); w.n++" + check + "w.whole()\nw.k++; w.mu.Unlock()", "w.add()", "assert failed"},
		{"own read and queued writer", "w.rw.RLock()" + check + "w.wholeR()\nw.rw.RUnlock()", "w.addRW()", ""},
		{"readers that ask for the write lock", "w.rw.RLock()" + check + "w.wholeW()\nw.rw.RUnlock()", "w.rw.RLock()" + check + "w.wholeW()\nw.rw.RUnlock()", ""},
		{"waits for one that waits", "w.mu.Lock(); stop()" + check + "w.free()\nw.mu.Unlock()", "w.other.Lock(); stop(); w.mu.Lock(); w.mu.Unlock(); w.other.Unlock()\n})\ns.Go(\"c\", func(*schedtest.Actor) { w.mu.Lock(); w.mu.Unlock()", "contract blocked at"},
		// Only the directives could block here, so no step comes between.
		{"opposite order", "w.mu.Lock()" + check + "w.free()\nw.mu.Unlock()", "w.other.Lock()" + check + "w.whole()\nw.other.Unlock()", ""},
		{"opposite order with a stop", "w.mu.Lock(); stop()" + check + "w.free()\nw.mu.Unlock()", "w.other.Lock(); stop()" + check + "w.whole()\nw.other.Unlock()", "contract blocked at"},
		{"program waits for the directive", "w.mu.Lock()" + check + "w.free()\nw.mu.Unlock()", "w.other.Lock(); w.mu.Lock(); w.mu.Unlock(); w.other.Unlock()", "contract blocked at"},
		{"program deadlock", "w.mu.Lock(); <-w.done; w.mu.Unlock()", check + "w.whole()", "deadlock"},
		{"program deadlock of two", "w.mu.Lock(); stop(); w.other.Lock()", "w.other.Lock(); stop(); w.mu.Lock()\n})\ns.Go(\"c\", func(*schedtest.Actor) {" + check + "w.whole()", "deadlock"},
		{"program deadlock with two readers",
			"w.rw.RLock(); w.done <- 1" + check + "w.whole()\nw.rw.RUnlock()",
			"w.rw.RLock(); w.done <- 1; w.mu.Lock(); w.mu.Unlock(); w.rw.RUnlock()\n})\ns.Go(\"c\", func(*schedtest.Actor) { w.mu.Lock(); <-w.done; <-w.done; w.rw.Lock(); w.rw.Unlock(); w.mu.Unlock()", "deadlock"},
		{"program deadlock with a queued writer",
			"w.rw.RLock(); w.done <- 1" + check + "w.whole()\nw.rw.RUnlock()",
			"w.mu.Lock(); w.rw.RLock(); <-w.done; stop(); w.rw.RLock(); w.rw.RUnlock(); w.rw.RUnlock(); w.mu.Unlock()\n})\ns.Go(\"c\", func(*schedtest.Actor) { w.rw.Lock(); w.rw.Unlock()", "deadlock"},
		{"program deadlock on a read lock left behind",
			"w.rw.RLock(); w.done <- 1" + check + "w.whole()\nw.rw.RUnlock()",
			"w.rw.RLock(); w.done <- 1\n})\ns.Go(\"c\", func(*schedtest.Actor) { w.mu.Lock(); <-w.done; <-w.done; w.rw.Lock(); w.rw.Unlock(); w.mu.Unlock()", "deadlock"},
		{"queued writer that waits for a directive",
			"w.rw.RLock(); stop()" + check + "w.free()\nw.rw.RUnlock()",
			"w.rw.Lock(); w.rw.Unlock()\n})\ns.Go(\"c\", func(*schedtest.Actor) { w.other.Lock(); stop(); w.rw.RLock(); w.rw.RUnlock(); w.other.Unlock()", "contract blocked at"},
		{"left locked", check + "w.whole()", "w.mu.Lock()", "contract blocked at"},
	} {
		for _, shared := range []bool{false, true} {
			yield(fmt.Sprintf("%s %t", tt.name, shared), shared, strings.NewReplacer("\t\tA\n", tt.a+"\n", "\t\tB\n", tt.b+"\n").Replace(waitProgram), tt.want)
		}
	}
}

// TestDirectiveCan checks that a held lock stops a probe in a directive as it
// does in the code of the probe.
func TestDirectiveCan(t *testing.T) {
	directiveCanPrograms(func(probe, program, want string) {

		_, err := compileDirectives(t, false, program).Explore(schedtest.Options{})
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("%s: want %q, got %v", probe, want, err)
		}
	})
}

func directiveCanPrograms(yield func(probe, program, want string)) {
	for _, probe := range []string{
		"\n//schedtest:assert w.whole()\nreturn true",
		"w.checked(); return true",
		"return w.whole()",
	} {
		for _, half := range []bool{false, true} {
			program := strings.Replace(waitProgram, "s.Go(\"a\"", "s.Invariant(func() bool { return CAN || w.n != w.k })\ns.Go(\"a\"", 1)
			want := ""
			if half {
				// The lock is held at times, so Can is not always true.
				program, want = strings.Replace(program, " || w.n != w.k", "", 1), "invariant failed"
			}
			program = strings.NewReplacer("CAN", "s.Can(func() bool { "+probe+" })", "\t\tA\n", "w.n++; w.k++\n", "\t\tB\n", "w.mu.Lock(); w.n++; stop(); w.k++; w.mu.Unlock()\n").Replace(program)
			program = strings.Replace(program, "w.n++; w.k++\n", "w.mu.Lock(); w.n++; w.k++; w.mu.Unlock()\n", 1)
			yield(probe, program, want)
		}
	}
}

// TestDirectiveReplaced checks a directive that takes a lock only through a
// method that ModelConfig.Replace replaces.
func TestDirectiveReplaced(t *testing.T) {
	directiveReplacedPrograms(func(check string, shared bool, program string) {
		cfg := replacedDirective(shared, program)
		m, err := cfg.Compile(snapshotprogram.Setup)
		if err != nil {
			t.Fatalf("%s: %v", check, err)
		}
		if _, err := m.Explore(schedtest.Options{Verify: true}); err != nil {
			t.Errorf("%s shared %t: %v", check, shared, err)
		}
	})
}

func directiveReplacedPrograms(yield func(check string, shared bool, program string)) {
	const extra = `
type view struct{ w *world }
func (v *view) ok() bool { return true }
func okLocked(v *view) bool { return v.w.whole() }
type viewer interface{ ok() bool }
func call(f func() bool) bool { return f() }
func callView(f func(*view) bool, v *view) bool { return f(v) }
`
	for _, check := range []string{"v.ok()", "viewer(v).ok()", "call(v.ok)", "call(viewer(v).ok)", "callView((*view).ok, v)"} {
		for _, shared := range []bool{false, true} {
			program := strings.NewReplacer("//LINE", extra+"\n//LINE", "\t\tA\n", "v := &view{w}\nstop()\n//schedtest:assert "+check+"\n_ = v.ok() // Replace wants a direct call\n", "\t\tB\n", "w.mu.Lock(); w.n++; stop(); w.k++; w.mu.Unlock()\n").Replace(waitProgram)
			yield(check, shared, program)
		}
	}
}

func replacedDirective(shared bool, program string) schedtest.ModelConfig {
	cfg := directiveConfig(shared, program)
	cfg.Replace = map[string]string{"snapshotprogram.view.ok": "okLocked"}
	return cfg
}
