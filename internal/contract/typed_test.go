package contract

import (
	"strings"
	"testing"
)

// TestTypes checks expressions whose types the rewrite has to find, in each
// kind of contract.
func TestTypes(t *testing.T) {
	const types = `
type point struct{ x, y int }
type world struct {
	queue
	d    time.Duration
	at   atomic.Int32
	p    point
	once sync.Once
}
type held struct{ point }
var _ context.Context
func (held) Held() int { return 1 }
func pick(q *queue, p point) *sync.Mutex { return &q.mu }
`
	code := strings.Replace(decls, `"sync"`, "\"context\"\n\t\"sync\"\n\t\"sync/atomic\"", 1) + types
	for _, expr := range []string{
		"w.d < time.Second",
		"int(w.d/time.Second) == 0",
		"context.Background().Err() == nil",
		"w.at.Load() == 0",
		"w.p == point{1, 2}",
		"w.p == point{y: 1, x: 2}",
		"!pick(&w.queue, point{1, 2}).Locked()",
		"!pick(w.next, point{x: w.rw.Readers(), y: 2}).Locked()",
		"func(m *sync.Mutex) bool { return !m.Locked() }(&w.mu)",
		"func(w held) bool { return w.Held() == 1 }(held{})",
		"w.d == time.Duration(w.rw.Readers()) && !w.once.Done()",
	} {
		t.Run(expr, func(t *testing.T) {
			for _, src := range []string{
				"//schedtest:requires " + expr + "\nfunc f(w *world) {}\n",
				"//schedtest:ensures " + expr + "\nfunc f(w *world) {}\n",
				"//schedtest:ensures old(" + expr + ")\nfunc f(w *world) {}\n",
				"func f(w *world) {\n//schedtest:assert " + expr + "\n}\n",
				"func f(w *world) {\n//schedtest:snapshot a = " + expr + "\n//schedtest:assert a\n}\n",
				"func f(w *world, k int) {\nswitch k {\ncase 1:\nk := 2\n_ = k\n//schedtest:snapshot a = " + expr + "\n//schedtest:assert a && k == 2\n}\n}\n",
			} {
				if _, err := rewrite(t, "", code+src); err != nil {
					t.Errorf("%v\n%s", err, src)
				}
			}
			if _, err := rewrite(t, "", code+"//schedtest:invariant "+expr+"\ntype W struct{ world }\n"); err != nil {
				t.Errorf("invariant: %v", err)
			}
		})
	}
}

// TestTypeErrors checks that no error in an expression gets lost, and where the
// rewrite reports it.
func TestTypeErrors(t *testing.T) {
	const f = "func f(q *queue, k int) {\n"
	for _, tt := range []struct{ name, code, want string }{
		{"receiver", f + "//schedtest:assert !q.nu.Locked()\n}\n", "p.go:21:23: q.nu undefined"},
		{"next to a lock state", f + "//schedtest:assert !q.mu.Locked() && q.nu\n}\n", "p.go:21:40: q.nu undefined"},
		{"wrong type of a lock state", f + "//schedtest:assert q.mu.Locked() == 1\n}\n", "p.go:21:"},
		{"argument on the way to one", f + "//schedtest:assert func(m *sync.Mutex) bool { return m.Locked() }(q)\n}\n", "p.go:21:"},
		{"parameter without lock state", f + "//schedtest:assert func(q queue) bool { return q.Locked() }(*q)\n}\n", "q.Locked undefined"},
		{"parameter that hides a mutex", "func f(m *sync.Mutex) {\n//schedtest:assert func(m int) bool { return m.Held() }(1)\n}\n", "m.Held undefined (type int"},
		{"assert of a number", f + "//schedtest:assert k + 1\n}\n", "p.go:21:20: k + 1 is not a bool"},
		{"assert of nothing", f + "//schedtest:assert f(q, k)\n}\n", "p.go:21:20: f(q, k) is not a bool"},
		{"requires", "//schedtest:requires q.mu.Free()\nfunc g(q *queue) {}\n", "p.go:20:27: q.mu.Free undefined"},
		{"invariant", "//schedtest:invariant l.q.mu.Free()\ntype L struct{ q queue }\n", "p.go:20:30: l.q.mu.Free undefined"},
		{"old of a parameter in the contract", "//schedtest:ensures func(k int) bool { return old(k) == 1 }(2)\nfunc g(k int) {}\n", "p.go:20:51: old: k has no value on entry"},
		{"old of a variable in the contract", "//schedtest:ensures func() bool { k := 1; return old(k+q.n) == k }()\nfunc g(q *queue) {}\n", "p.go:20:54: old: k has no value on entry"},
		{"old with spread", "//schedtest:ensures old(k...) == 1\nfunc g(k int) {}\n", "p.go:20:21: old takes one value"},
		{"nested spread", "//schedtest:ensures old(old(k...)) == 1\nfunc g(k int) {}\n", "p.go:20:25: old takes one value"},
		{"old without a value", "//schedtest:ensures old() == 1\nfunc g(k int) {}\n", "p.go:20:21: old takes one value"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if out, err := rewrite(t, "", decls+tt.code); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("want %q, got %v\n%s", tt.want, err, out)
			}
		})
	}
	if _, err := rewrite(t, "", decls+"//schedtest:ensures old(func(k int) int { return k }(k)) == k\nfunc g(k int) {}\n"); err != nil {
		t.Error("function literal within old:", err)
	}
}

// TestHiddenNames checks contracts in a program that gives predeclared names
// another meaning.
func TestHiddenNames(t *testing.T) {
	const f = `
//schedtest:requires q.n == 0
//schedtest:ensures q.n == old(q.n)+1 && !q.mu.Locked()
func f(q *queue) {
	//schedtest:snapshot a = q.n
	q.n++
	//schedtest:assert a == q.n-1
}
`
	for _, tt := range []struct{ code, want string }{
		{"const true, false = 1 == 2, 1 == 1", ""},
		{"func true() {}", ""},
		{"type any int", ""},
		{"type nil int", ""},
		{"type bool int", "p.go:20:6: contracts need the predeclared bool"},
		{"type string []byte", "p.go:20:6: contracts need the predeclared string"},
		{"type int int32", "p.go:20:6: contracts need the predeclared int"},
	} {
		if _, err := rewrite(t, "", decls+tt.code+"\n"+f); tt.want == "" && err != nil || tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)) {
			t.Errorf("%s: want %q, got %v", tt.code, tt.want, err)
		}
	}
}

// TestHiddenStubTypes checks that a contract needs only the predeclared types
// that the declarations of its own stubs use.
func TestHiddenStubTypes(t *testing.T) {
	const locks = "(m *sync.Mutex, rw *sync.RWMutex, wg *sync.WaitGroup, o *sync.Once, c *sync.Cond) {}\n"
	for _, tt := range []struct{ expr, want string }{
		{"m.Held()", ""},
		{"!m.Locked() && !rw.Held() && !rw.RHeld() && !rw.Locked() && !o.Done()", ""},
		{"rw.Readers() == 0", "p.go:20:6: contracts need the predeclared int"},
		{"wg.Count() == 0", "p.go:20:6: contracts need the predeclared int"},
		{"c.Waiters() == 0", "p.go:20:6: contracts need the predeclared int"},
	} {
		if _, err := rewrite(t, "", decls+"type int int32\n//schedtest:requires "+tt.expr+"\nfunc f"+locks); tt.want == "" && err != nil || tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)) {
			t.Errorf("%s: want %q, got %v", tt.expr, tt.want, err)
		}
	}
	// The stubs of a lock order take only strings.
	const order = "//schedtest:lockorder queue.mu < queue.other\n//schedtest:lockorder queue.mu by n\n"
	if _, err := rewrite(t, "", decls+"type bool int32\n"+order); err != nil {
		t.Error(err)
	}
	if _, err := rewrite(t, "", decls+"type string []byte\n"+order); err == nil || !strings.Contains(err.Error(), "p.go:20:6: contracts need the predeclared string") {
		t.Error(err)
	}
}

// TestTypeOfOtherPackage checks a value whose type the file cannot name. The
// variable of a snapshot takes the type of its value. A value of old becomes a
// parameter, which needs a name.
func TestTypeOfOtherPackage(t *testing.T) {
	code := strings.Replace(decls, `"sync"`, "\"os\"\n\t\"sync\"", 1) + "var mode = os.ModeDir\n"
	if _, err := rewrite(t, "", code+"func f() {\n//schedtest:snapshot a = mode\n//schedtest:assert a == mode\n}\n"); err != nil {
		t.Error(err)
	}
	_, err := rewrite(t, "", code+"//schedtest:ensures old(mode) == mode\nfunc f() {}\n")
	if err == nil || !strings.Contains(err.Error(), "p.go:22:25: old(mode) has a type from io/fs, which this file does not import") {
		t.Error(err)
	}
}

func TestOldInLockReceiver(t *testing.T) {
	for _, expr := range []string{
		"!locks[old(i)].Locked()",
		"!locks[old(i)].Locked() && !locks[old(i+1)].Held()",
		"!locks[old(rw.Readers())].Locked()",
	} {
		if _, err := rewrite(t, "", decls+"//schedtest:ensures "+expr+"\nfunc test(locks []sync.Mutex, i int, rw *sync.RWMutex){}\n"); err != nil {
			t.Error(expr, err)
		}
	}
	_, err := rewrite(t, "", decls+"//schedtest:ensures func(i int) bool { return !locks[old(i)].Locked() }(0)\nfunc test(locks []sync.Mutex){}\n")
	if err == nil || !strings.Contains(err.Error(), "i has no value on entry") {
		t.Error(err)
	}
}

func TestOldLockBindings(t *testing.T) {
	for _, expr := range []string{"old(m.Locked())", "old(func() bool { return m.Locked() }())", "old(m).Locked()"} {
		_, err := rewrite(t, "", decls+"//schedtest:ensures func(m *sync.Mutex) bool { return "+expr+" }(other)\nfunc test(m,other *sync.Mutex){}\n")
		if err == nil || !strings.Contains(err.Error(), "m has no value on entry") {
			t.Error(expr, err)
		}
	}
	_, err := rewrite(t, "", decls+"//schedtest:ensures old(func(m *sync.Mutex) bool { return m.Locked() }(other))\nfunc test(m,other *sync.Mutex){}\n")
	if err != nil {
		t.Error(err)
	}
}

func TestLockStateNames(t *testing.T) {
	_, err := rewrite(t, "", decls+"//schedtest:ensures q.mu.Locked() && q.rw.Readers() == 0 && !schedtest_int && schedtest_bool >= 0\nfunc test(q *queue, schedtest_bool int, schedtest_int bool){}\n")
	if err != nil {
		t.Error(err)
	}
	_, err = rewrite(t, "", decls+"//schedtest:ensures func(schedtest_bool int) bool { return q.mu.Locked() }(0)\nfunc test(q *queue){}\n")
	if err != nil {
		t.Error(err)
	}
}
