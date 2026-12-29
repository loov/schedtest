package modeltest

import (
	"bytes"
	"fmt"
	"os"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/modeltest/testdata/snapshotprogram"
)

// reading has methods that take snapshots.
type reading struct {
	mu, other sync.Mutex
	rw        sync.RWMutex
	n, m      int
}

func (c *reading) add(k int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	//schedtest:snapshot before = c.n
	c.n += k
	//schedtest:assert c.n == before+k
}

// tail works on after the assert, with the lock still held.
func (c *reading) tail(k int) {
	c.mu.Lock()
	//schedtest:snapshot before = c.n
	//schedtest:assert before < 9
	c.n = 0
	c.other.Lock()
	c.m ^= 1
	c.other.Unlock()
	c.n = k
	c.mu.Unlock()
}

func (c *reading) read(k int) {
	c.rw.RLock()
	//schedtest:snapshot before = c.m
	c.other.Lock()
	c.other.Unlock()
	//schedtest:assert c.m == before
	c.rw.RUnlock()
	c.rw.Lock()
	//schedtest:snapshot write = c.m
	c.m += k
	//schedtest:assert c.m == write+k
	c.rw.Unlock()
}

// call holds the lock while it calls a function value, which cannot wait.
func (c *reading) call(f func()) {
	c.mu.Lock()
	//schedtest:snapshot before = c.n
	f()
	//schedtest:assert c.n == before+1
	c.mu.Unlock()
}

func (c *reading) wait() {
	c.mu.Lock()
	for c.n < 0 {
		sync.NewCond(&c.mu).Wait()
	}
	c.mu.Unlock()
}

// readingCase runs a method of reading in several actors.
type readingCase struct {
	name          string
	actors, times int
}

func (c readingCase) setup(s *schedtest.Scenario) {
	a := &reading{}
	s.Group("a", c.actors, func(actor *schedtest.Actor) {
		for range c.times {
			switch c.name {
			case "add":
				a.add(1)
			case "tail":
				a.tail(actor.Index())
			case "read":
				a.read(1)
			case "call":
				a.wait()
				a.call(func() { a.n++ })
			}
		}
	})
}

var readingCases = []readingCase{{"add", 5, 4}, {"tail", 5, 3}, {"read", 4, 3}, {"call", 4, 3}}

// TestSnapshotStates checks that a snapshot adds no states while a lock guards
// the value, which is part of the state anyway.
func TestSnapshotStates(t *testing.T) {
	src, err := os.ReadFile("contract_snapshotstates_test.go")
	if err != nil {
		t.Fatal(err)
	}
	without := bytes.ReplaceAll(src, []byte("//schedtest"+":"), []byte("//"))
	for _, c := range readingCases {
		c.actors, c.times = 2, 2
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			var states []int
			for _, text := range [][]byte{without, src} {
				cfg := schedtest.ModelConfig{Overlay: map[string][]byte{"contract_snapshotstates_test.go": text}}
				m, err := schedtest.CompileCaseWithConfig(cfg, c, func(s *schedtest.Scenario, c readingCase) { c.setup(s) })
				if err != nil {
					t.Fatal(err)
				}
				r, err := m.Explore(schedtest.Options{})
				if err != nil {
					t.Fatal(err)
				}
				states = append(states, r.States)
			}
			if states[0] != states[1] {
				t.Errorf("%d states with snapshots, %d without", states[1], states[0])
			}
		})
	}
}

// TestSnapshotActs lets another actor change a value between a directive that
// keeps it and an operation in the same step. Each schedule without a switch
// there passes.
func TestSnapshotActs(t *testing.T) {
	snapshotActsPrograms(func(name string, shared bool, program string) {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := compileDirectives(t, shared, program)

			if _, err := m.Explore(schedtest.Options{}); err == nil || !strings.Contains(err.Error(), " failed at program.go") {
				t.Error("want a failed check, got", err)
			}
		})
	})
}

func snapshotActsPrograms(yield func(name string, shared bool, program string)) {
	const program = `package snapshotprogram

import ("context"; "sync"; "sync/atomic")
import "github.com/loov/schedtest"

type world struct {
	mu     sync.Mutex
	rw     sync.RWMutex
	once   sync.Once
	cond   *sync.Cond
	group  sync.WaitGroup
	at     atomic.Int32
	hits   chan int
	done   chan int
	ctx    context.Context
	cancel func()
	n      int
}

//LINE
func Setup(s *schedtest.Scenario) {
	w := &world{hits: make(chan int, 1), done: make(chan int)}
	w.cond = sync.NewCond(&w.mu)
	w.ctx, w.cancel = context.WithCancel(context.Background())
	s.Go("a", func(*schedtest.Actor) { FIRST(w) })
	s.Go("b", func(*schedtest.Actor) { CHANGE })
}

func snapshot(w *world) {
	//schedtest:snapshot before = READ
	ACT
	//schedtest:assert READ == before
}

//schedtest:ensures READ == old(READ)
func ensures(w *world) { ACT }
`
	for _, tt := range []struct {
		read, change, act string
		shared            bool
	}{
		{"len(w.hits)", "w.hits <- 1", "close(w.done)", false},
		{"len(w.hits)", "w.hits <- 1", "w.cancel()", false},
		{"len(w.hits)", "w.hits <- 1", "w.cond.Broadcast()", false},
		{"len(w.hits)", "w.hits <- 1", "w.group.Add(1)", false},
		{"w.at.Load()", "w.at.Add(1)", "close(w.done)", false},
		{"w.ctx.Err() == nil", "w.cancel()", "close(w.done)", false},
		{"w.mu.Locked()", "w.mu.Lock()", "close(w.done)", false},
		{"w.rw.Locked()", "w.rw.Lock()", "close(w.done)", false},
		{"w.rw.Readers()", "w.rw.RLock()", "close(w.done)", false},
		{"w.group.Count()", "w.group.Add(1)", "close(w.done)", false},
		{"w.once.Done()", "w.once.Do(func() {})", "close(w.done)", false},
		{"w.n", "w.n++", "close(w.done)", true},
	} {
		for _, first := range []string{"snapshot", "ensures"} {
			yield(first+" "+tt.read+" "+tt.act, tt.shared, strings.NewReplacer("READ", tt.read, "CHANGE", tt.change, "ACT", tt.act, "FIRST", first).Replace(program))
		}
	}
}

// compileDirectives compiles a program whose Setup follows a line //LINE.
func compileDirectives(t *testing.T, shared bool, program string) schedtest.Machine[schedtest.ModelState] {
	t.Helper()
	m, err := directiveConfig(shared, program).Compile(snapshotprogram.Setup)
	if err != nil {
		t.Fatalf("%v\n%s", err, program)
	}
	return m
}

// directiveProgram has an actor that runs FIRST, and one that runs CHANGE once
// the first one lets it.
const directiveProgram = `package snapshotprogram

import ("context"; "errors"; "fmt"; "slices"; "sync"; "sync/atomic")
import "github.com/loov/schedtest"

type world struct {
	mu, busy sync.Mutex
	rw       sync.RWMutex
	once     sync.Once
	cond     *sync.Cond
	at, go1  atomic.Int32
	seen     sync.Map
	hits     chan int
	done     chan int
	ctx      context.Context
	cancel   func()
	n, k     int
}

var total, limit = 0, 9

type loader interface{ Load() int32 }
type fixed int32
func (f fixed) Load() int32 { return int32(f) }
type lazy struct{ w *world }
func (l lazy) Load() int32 { return l.w.at.Load() }

func read[T loader](x T) int32 { return x.Load() }
func present(m *sync.Map) bool { _, ok := m.Load(1); return ok }
func try(mu *sync.Mutex) bool { if mu.TryLock() { mu.Unlock(); return true }; return false }
func late(w *world) (n int32) { defer func() { n = w.at.Load() }(); return 0 }
type sizer interface{ size() int }
type resizer interface{ size(int) int }
type sized struct{ w *world }
func (s sized) size() int { return int(s.w.at.Load()) }
type resized struct{}
func (resized) size(n int) int { return n }
func sizeOf(s sizer) int { return s.size() }
func resize(s resizer) int { return s.size(1) }
func double(n int32) int32 { return 2 * n }
func count(w *world) int { return w.n }
func once(w *world) int { w.once.Do(func() {}); return len(w.hits) }

// Methods that library code calls.
type fault struct{}
func (fault) Error() string { return "fault" }
type textFault struct{ w *world }
func (f textFault) Error() string { if f.w.at.Load() == 0 { return "zero" }; return "set" }
type isFault struct{ fault; w *world }
func (f isFault) Is(error) bool { return f.w.at.Load() != 0 }
type asFault struct{ fault; w *world }
func (f asFault) As(any) bool { return f.w.at.Load() != 0 }
type nextFault struct{ fault; w *world }
func (f nextFault) Unwrap() error { if f.w.at.Load() == 0 { return nil }; return context.Canceled }
type nextFaults struct{ fault; w *world }
func (f nextFaults) Unwrap() []error { if f.w.at.Load() == 0 { return nil }; return []error{context.Canceled} }
var _ fmt.Stringer
var _ = slices.Max[[]int]
func as(err error) bool { var e textFault; return errors.As(err, &e) }

// Contracts in what a directive calls do not run.
func size(w *world) int { w.mu.Lock(); defer w.mu.Unlock(); return len(w.hits) }
func innerAssert(w *world) int32 {
	//schedtest:assert size(w) >= 0
	return w.at.Load()
}
func innerSnapshot(w *world) int32 {
	//schedtest:snapshot n = size(w)
	x := w.at.Load()
	//schedtest:assert n >= 0
	return x
}
//schedtest:requires size(w) >= 0
//schedtest:ensures size(w) >= old(size(w))
func innerCall(w *world) int32 { return w.at.Load() }
func innerQuiet(w *world) int {
	//schedtest:snapshot n = w.at.Load()
	//schedtest:assert w.at.Load() >= 0 && n >= 0
	return len(w.hits)
}
func again(w *world, n int) int32 {
	if n == 0 { return 0 }
	//schedtest:assert again(w, 0) == 0 && size(w) >= 0
	return again(w, n-1) + w.at.Load()
}

// The two counters of a pair change together under a lock.
func whole(w *world) bool { w.mu.Lock(); defer w.mu.Unlock(); return w.n == w.k }
func wholeRead(w *world) bool { w.rw.RLock(); defer w.rw.RUnlock(); return w.n == w.k }
func wholeWrite(w *world) bool { w.rw.Lock(); defer w.rw.Unlock(); return w.n == w.k }
func wholeAt(w *world) bool { w.mu.Lock(); defer w.mu.Unlock(); return w.at.Load() == w.go1.Load() }
type locker interface{ Lock(); Unlock() }
func wholeOwn(w *world) bool { l := locker(&w.mu); l.Lock(); defer l.Unlock(); return w.n == w.k }
func locked(w *world, l sync.Locker) bool { l.Lock(); defer l.Unlock(); return w.n == w.k }
func wholeMutex(w *world) bool { return locked(w, &w.mu) }
func wholeCond(w *world) bool { return locked(w, w.cond.L) }
func wholeLocker(w *world) bool { return locked(w, w.rw.RLocker()) }

//LINE
func Setup(s *schedtest.Scenario) {
	w := &world{hits: make(chan int, 1), done: make(chan int)}
	w.cond = sync.NewCond(&w.mu)
	w.ctx, w.cancel = context.WithCancel(context.Background())
	s.Go("a", func(*schedtest.Actor) { FIRST })
	s.Go("b", func(*schedtest.Actor) { CHANGE })
}

func assert(w *world) {
	ACT
	//schedtest:assert CHECK
}

func snapshot(w *world) {
	ACT
	//schedtest:snapshot ok = CHECK
	//schedtest:assert ok
}

//schedtest:requires CHECK
func required(w *world) {}
func requires(w *world) { ACT; required(w) }

//schedtest:ensures CHECK
func ensures(w *world) { ACT }

//schedtest:ensures CHECK
func deferred(w *world) { defer func() { ACT }() }

//schedtest:ensures old(CHECK)
func saves(w *world) {}
func old(w *world) { ACT; saves(w) }

func plain(w *world) {
	ACT
	if !(PLAIN) { panic("plain failed") }
}
`

// TestDirectiveStarts lets another actor run between an operation and a
// directive after it that reads what plain code would stop for. The operation
// is what enables the other actor.
func TestDirectiveStarts(t *testing.T) {
	directiveStartsPrograms(func(name string, shared bool, program string, first string) {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := compileDirectives(t, shared, program)

			for _, opts := range []schedtest.Options{{}, {Reduction: schedtest.ReductionPartialOrder, Verify: true}, {Reduction: schedtest.ReductionDynamicOrder}, {Reduction: schedtest.ReductionDPOR}, {Auto: true}} {
				_, err := m.Explore(opts)
				if err == nil || !strings.Contains(err.Error(), " failed") || strings.Contains(err.Error(), "TestDirective") {
					t.Fatalf("%+v: want a failed check, got %v", opts, err)
				}
				if first == "assert" && !strings.Contains(err.Error(), "contract") {
					t.Fatalf("the steps do not show the start of the directive: %v", err)
				}
			}
		})
	})
}

func directiveStartsPrograms(yield func(name string, shared bool, program string, first string)) {
	const add = "w.at.Add(1)"
	type directiveCase struct {
		act, check, change string
		shared             bool
		in                 []string
	}
	every := []string{"plain", "assert", "ensures", "snapshot", "requires", "deferred", "old"}
	var cases []directiveCase
	for _, tt := range []struct{ act, check, change string }{
		{"close(w.done)", "w.at.Load() == 0", "<-w.done; " + add},
		{"w.go1.Store(1)", "w.at.Load() == 0", "if w.go1.Load() == 1 { " + add + " }"},
		{"w.hits <- 1", "w.at.Load() == 0", "<-w.hits; " + add},
		{"w.cancel()", "w.at.Load() == 0", "if w.ctx.Err() != nil { " + add + " }"},
		{"w.mu.Lock(); w.go1.Store(1); w.mu.Unlock()", "w.at.Load() == 0", "w.mu.Lock(); if w.go1.Load() == 1 { " + add + " }; w.mu.Unlock()"},
		{"w.rw.RLock(); w.go1.Store(1); w.rw.RUnlock()", "w.at.Load() == 0", "w.rw.Lock(); if w.go1.Load() == 1 { " + add + " }; w.rw.Unlock()"},
		// Each way to reach the read.
		{"close(w.done)", "read(&w.at) == 0", "<-w.done; " + add},
		{"close(w.done)", "read(loader(lazy{w})) == 0", "<-w.done; " + add},
		{"close(w.done)", "func(l loader) bool { return l.Load() == 0 }(lazy{w})", "<-w.done; " + add},
		{"close(w.done)", "func(f func() int32) bool { return f() == 0 }(w.at.Load)", "<-w.done; " + add},
		{"close(w.done)", "late(w) == 0", "<-w.done; " + add},
		{"close(w.done)", "len(w.hits) == 0 && w.at.Load() == 0", "<-w.done; " + add},
		{"close(w.done)", "!present(&w.seen)", "<-w.done; w.seen.Store(1, 1)"},
		{"close(w.done)", "try(&w.busy)", "<-w.done; w.busy.Lock()"},
		// The program stops at Do, so others can change what comes next.
		{"w.once.Do(func() {}); close(w.done)", "once(w) == 0", "<-w.done; w.hits <- 1"},
	} {
		cases = append(cases, directiveCase{tt.act, tt.check, tt.change, false, every})
	}
	// Library code calls methods and functions of the program.
	for _, tt := range []struct{ act, check, change string }{
		{"close(w.done)", "!errors.Is(isFault{w: w}, context.Canceled)", "<-w.done; " + add},
		{"close(w.done)", "!errors.Is(errors.Join(errors.New(\"x\"), isFault{w: w}), context.Canceled)", "<-w.done; " + add},
		{"close(w.done)", "!errors.Is(fmt.Errorf(\"%w\", isFault{w: w}), context.Canceled)", "<-w.done; " + add},
		{"close(w.done)", "!errors.Is(nextFault{w: w}, context.Canceled)", "<-w.done; " + add},
		{"close(w.done)", "!errors.Is(nextFaults{w: w}, context.Canceled)", "<-w.done; " + add},
		{"close(w.done)", "errors.Unwrap(nextFault{w: w}) == nil", "<-w.done; " + add},
		{"close(w.done)", "!as(asFault{w: w})", "<-w.done; " + add},
		{"close(w.done)", "textFault{w}.Error() == \"zero\"", "<-w.done; " + add},
		{"close(w.done)", "fmt.Sprintf(\"%v\", textFault{w}) == \"zero\"", "<-w.done; " + add},
		{"close(w.done)", "fmt.Sprintln(textFault{w}) == \"zero\\n\"", "<-w.done; " + add},
		{"close(w.done)", "fmt.Errorf(\"%v\", textFault{w}).Error() == \"zero\"", "<-w.done; " + add},
		{"close(w.done)", "slices.IndexFunc([]int{1}, func(int) bool { return w.at.Load() == 0 }) == 0", "<-w.done; " + add},
		// The locks of a contract inside do not count.
		{"close(w.done)", "innerAssert(w) == 0", "<-w.done; " + add},
		{"close(w.done)", "innerSnapshot(w) == 0", "<-w.done; " + add},
		{"close(w.done)", "innerCall(w) == 0", "<-w.done; " + add},
		{"close(w.done)", "again(w, 2) == 0", "<-w.done; " + add},
	} {
		cases = append(cases, directiveCase{tt.act, tt.check, tt.change, false, every[:3]})
	}
	// With SharedMemory a plain variable is no different.
	for _, tt := range []struct{ act, check, change string }{
		{"close(w.done)", "w.n == 0", "<-w.done; w.n++"},
		{"w.k++", "w.n == 0", "if w.k == 1 { w.n++ }"},
		{"w.mu.Lock(); w.k++; w.mu.Unlock()", "count(w) == 0", "w.mu.Lock(); if w.k == 1 { w.n++ }; w.mu.Unlock()"},
		{"close(w.done)", "count(w) == 0", "<-w.done; w.n++"},
		{"close(w.done)", "func(f func(*world) int) bool { return f(w) == 0 }(count)", "<-w.done; w.n++"},
		{"close(w.done)", "func(p *int) bool { return *p == 0 }(&w.n)", "<-w.done; w.n++"},
		{"close(w.done)", "total == 0", "<-w.done; total++"},
		{"close(w.done)", "w.at.Load() == 0", "<-w.done; " + add},
	} {
		cases = append(cases, directiveCase{tt.act, tt.check, tt.change, true, every})
	}
	for _, tt := range cases {
		for _, first := range tt.in {
			if first == "deferred" && strings.HasPrefix(tt.act, "w.hits") {
				continue
			}
			yield(fmt.Sprintf("%s %s %s %t", first, tt.act, tt.check, tt.shared), tt.shared, strings.NewReplacer("ACT", tt.act, "CHECK", tt.check, "PLAIN", tt.check, "CHANGE", tt.change, "FIRST", first+"(w)").Replace(directiveProgram), first)
		}
	}
}

// TestDirectiveLocal checks what plain code stops for in a function that shares
// only what it makes itself: a variable that a literal captures, and a store to
// new memory before it looks at a channel.
func TestDirectiveLocal(t *testing.T) {
	directiveLocalPrograms(func(run, program string) {

		if _, err := compileDirectives(t, true, program).Explore(schedtest.Options{}); err == nil || !strings.Contains(err.Error(), "assert failed") {
			t.Errorf("%s: want a failed assert, got %v", run, err)
		}
	})
}

func directiveLocalPrograms(yield func(run, program string)) {
	const program = `package snapshotprogram

import "github.com/loov/schedtest"

//LINE
func Setup(s *schedtest.Scenario) {
	s.Go("a", func(*schedtest.Actor) { RUN })
}

func captured() {
	n, done := 0, make(chan int)
	go func() { <-done; n++ }()
	close(done)
	//schedtest:assert n == 0
}

func stored(hits, done chan int) {
	go send(hits, done)
	close(done)
	//schedtest:assert length(hits) == 0
}

func send(hits, done chan int) { <-done; hits <- 1 }
func length(hits chan int) int { p := new(int); *p = 1; return len(hits) }
`
	for _, run := range []string{"captured()", "stored(make(chan int, 1), make(chan int))"} {
		yield(run, strings.Replace(program, "RUN", run, 1))
	}
}

// TestDirectiveStays checks directives that start in the step before them: plain
// code would not stop for what they read, or nothing that the step did matters
// to others. A directive never stops halfway.
func TestDirectiveStays(t *testing.T) {
	directiveStaysPrograms(func(name string, shared bool, programs [2]string, more bool) {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var states [2]int
			for i, program := range programs {
				m := compileDirectives(t, shared, program)
				r, err := m.Explore(schedtest.Options{Verify: true})
				if err != nil {
					t.Fatal(err)
				}
				states[i] = r.States
			}
			if states[1] > states[0] != more {
				t.Errorf("%d states, and %d with a check that reads nothing", states[1], states[0])
			}
		})
	})
}

func directiveStaysPrograms(yield func(name string, shared bool, programs [2]string, more bool)) {
	const later = "<-w.done; w.at.Add(1); w.hits <- 1; w.n++"
	for _, tt := range []struct {
		act, check, change string
		shared             bool
	}{
		{"close(w.done)", "len(w.hits) == 0", later, false},
		{"close(w.done)", "w.ctx.Err() == nil", "<-w.done; w.cancel()", false},
		{"close(w.done)", "!w.busy.Locked()", "<-w.done; w.busy.Lock()", false},
		{"close(w.done)", "limit == 9", later, true}, // nothing writes it
		{"close(w.done)", "innerQuiet(w) == 0", later, false},
		{"sizeOf(sized{w}); close(w.done)", "resize(resized{}) == 1", later, false},              // calls no other size
		{"close(w.done)", "!errors.Is(context.Canceled, context.DeadlineExceeded)", later, true}, // the model reads its own memory
		{"close(w.done)", "func(a [2]int, i int) bool { return a[i] == 0 }([2]int{}, 1)", later, true},
		{"close(w.done)", "func(f func(int32) int32) bool { return f(1) == 2 }(double)", later, false},
		{"close(w.done)", "func(l loader) bool { return len(w.hits) == 0 }(fixed(1))", later, false},
		{"w.busy.Lock()", "w.at.Load() >= 0", "w.at.Add(1)", false},
		{"close(w.done)", "w.at.Load() == w.at.Load()", later, false},
	} {
		for _, first := range []string{"assert", "requires", "ensures"} {
			var programs [2]string
			for i, check := range []string{"w != nil", tt.check} {
				programs[i] = strings.NewReplacer("ACT", tt.act, "CHECK", check, "PLAIN", "true", "CHANGE", tt.change, "FIRST", first+"(w)").Replace(directiveProgram)
			}
			yield(first+" "+tt.act+" "+tt.check, tt.shared, programs, strings.Count(tt.check, "at.Load") == 2)
		}
	}
}

// TestSnapshotDeferred checks that an atomic that a snapshot runs in a deferred
// call counts as an act, as a plain call does. The close after it then lets
// others run first.
func TestSnapshotDeferred(t *testing.T) {
	snapshotDeferredPrograms(func(name, program, want string) {

		_, err := compileDirectives(t, false, program).Explore(schedtest.Options{})
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("%s: want %q, got %v", name, want, err)
		}
	})
}

func snapshotDeferredPrograms(yield func(name, program, want string)) {
	const helper = "\nfunc loads(w *world) int { defer w.at.Load(); return w.n }" +
		"\nfunc swaps(w *world) int { defer w.at.CompareAndSwap(7, 1); return w.n }" +
		"\nfunc direct(w *world) int { w.at.Load(); return w.n }" +
		"\nfunc nothing(w *world) int { return w.n }\n"
	for name, want := range map[string]string{"loads": "assert failed", "swaps": "assert failed", "direct": "assert failed", "nothing": ""} {
		body := "\n//schedtest:snapshot n = " + name + "(w)\nclose(w.done)\n//schedtest:assert w.n == n\n"
		program := strings.NewReplacer("ACT", "", "CHECK", "true", "PLAIN", "true", "CHANGE", "w.mu.Lock(); w.n++; w.mu.Unlock()", "FIRST", body, "//LINE", helper+"\n//LINE").Replace(directiveProgram)
		yield(name, program, want)
	}
}

// TestDirectiveLocks checks a correct program whose directive calls a helper
// that takes the lock. The directive has to wait there for an actor that has
// changed half of the pair.
func TestDirectiveLocks(t *testing.T) {
	directiveLocksPrograms(func(name string, shared bool, program string) {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := compileDirectives(t, shared, program)

			if _, err := m.Explore(schedtest.Options{Verify: true}); err != nil {
				t.Error(err)
			}
		})
	})
}

func directiveLocksPrograms(yield func(name string, shared bool, program string)) {
	const (
		pair   = "w.mu.Lock(); w.n++; w.k++; w.mu.Unlock()"
		read   = "w.rw.Lock(); w.n++; w.k++; w.rw.Unlock()"
		atomic = "w.mu.Lock(); w.at.Add(1); w.go1.Add(1); w.mu.Unlock()"
	)
	for _, tt := range []struct {
		act, check string
		shared     bool
	}{
		{pair, "whole(w)", true},
		{read, "wholeRead(w)", true},
		{read, "wholeWrite(w)", true},
		{atomic, "wholeAt(w)", false},
		{atomic, "wholeAt(w)", true},
		{pair, "wholeMutex(w)", true},
		{pair, "wholeCond(w)", true},
		{pair, "wholeOwn(w)", true},
		{read, "wholeLocker(w)", true},
		{pair, "func(w *world, f func(*world) bool) bool { return f(w) }(w, whole)", true},
		{pair, "count(w) >= 0 && whole(w)", true},
	} {
		for _, first := range []string{"plain", "assert", "snapshot", "requires", "ensures", "deferred"} {
			yield(fmt.Sprintf("%s %s %t", first, tt.check, tt.shared), tt.shared, strings.NewReplacer("ACT", tt.act, "CHECK", tt.check, "PLAIN", tt.check, "CHANGE", tt.act, "FIRST", first+"(w)").Replace(directiveProgram))
		}
	}
}

// TestDirectiveInside runs directives that read an atomic where the program
// cannot switch actors: in Setup, in a probe, in an invariant and in the code
// of another contract.
func TestDirectiveInside(t *testing.T) {
	directiveInsidePrograms(func(shared bool, with, without string) {
		if _, err := compileDirectives(t, shared, with).Explore(schedtest.Options{Verify: true}); err != nil {
			t.Errorf("shared %t with an invariant: %v", shared, err)
		}
		m := compileDirectives(t, shared, without)
		for _, reduction := range []schedtest.Reduction{schedtest.ReductionNone, schedtest.ReductionPartialOrder, schedtest.ReductionDynamicOrder, schedtest.ReductionDPOR} {
			if _, err := m.Explore(schedtest.Options{Reduction: reduction, Verify: true}); err != nil {
				t.Errorf("shared %t %v: %v", shared, reduction, err)
			}
		}
	})
}

func directiveInsidePrograms(yield func(shared bool, with, without string)) {
	const program = `package snapshotprogram

import "sync/atomic"
import "github.com/loov/schedtest"

type world struct {
	n    atomic.Int32
	done chan int
}

//schedtest:requires w.n.Load() >= 0
//schedtest:ensures w.n.Load() >= old(w.n.Load())
func (w *world) get() int32 {
	//schedtest:snapshot before = w.n.Load()
	v := w.n.Load()
	//schedtest:assert v >= before
	return v
}

//LINE
func Setup(s *schedtest.Scenario) {
	w := &world{done: make(chan int)}
	w.n.Store(1)
	w.get()
	INVARIANT
	s.Go("a", func(*schedtest.Actor) {
		close(w.done)
		//schedtest:assert w.get() >= 1
	})
	s.Go("b", func(*schedtest.Actor) { w.n.Add(1) })
}
`
	const invariant = "s.Invariant(func() bool { return w.get() >= 1 && s.Can(func() bool { return w.get() >= 1 }) })"
	for _, shared := range []bool{false, true} {
		yield(shared, strings.Replace(program, "INVARIANT", invariant, 1), strings.Replace(program, "INVARIANT", "", 1))
	}
}

// laneTable has a slot for each worker.
type laneTable struct {
	mu    sync.Mutex
	slots []int
}

// own keeps the value of the slot of the worker itself.
func (w *laneTable) own(a *schedtest.Actor, id worker) {
	//schedtest:snapshot me = id
	w.mu.Lock()
	//schedtest:snapshot before = w.slots[id]
	a.Step("work")
	w.slots[id]++
	//schedtest:assert w.slots[id] == before+1 && me == id
	w.mu.Unlock()
}

// first keeps the value of slot 0 for each worker.
func (w *laneTable) first(a *schedtest.Actor, id worker) {
	w.mu.Lock()
	//schedtest:snapshot before = w.slots[0]
	a.Step("work")
	w.slots[id]++
	//schedtest:assert before < 9
	w.mu.Unlock()
}

// TestSnapshotLanes merges workers that keep a value of their own slot, and no
// workers that keep one of a fixed slot.
func TestSnapshotLanes(t *testing.T) {
	for _, first := range []bool{false, true} {
		m, err := schedtest.CompileCase(first, func(s *schedtest.Scenario, first bool) {
			w := &laneTable{slots: make([]int, 3)}
			for id := range worker(3) {
				if first {
					s.Go("worker", func(a *schedtest.Actor) { w.first(a, id) })
				} else {
					s.Go("worker", func(a *schedtest.Actor) { w.own(a, id) })
				}
			}
			schedtest.Lanes(s, 0, w.slots)
		})
		if err != nil {
			t.Fatal(err)
		}
		full := m.Search(t, schedtest.Options{})
		got := m.Search(t, schedtest.Options{Symmetry: true, Verify: true})
		if refused := strings.Contains(m.Explain(schedtest.Options{Symmetry: true}), "no states merge"); refused != first || got.States < full.States == first {
			t.Errorf("first %t: %d of %d states, refused %t", first, got.States, full.States, refused)
		}
	}
}

//schedtest:ensures old(does(op))
func savesResult(op func()) {}

func does(op func()) bool { op(); return true }

// TestSnapshotRelease checks that an Unlock in a snapshot, which releases
// nothing, never counts as an act, whichever way the model runs it. If it
// did, others could run between the snapshot and the Broadcast.
func TestSnapshotRelease(t *testing.T) {
	release := func(s *schedtest.Scenario, form string) {
		var mu sync.Mutex
		var rw, read sync.RWMutex
		mu.Lock()
		rw.Lock()
		read.RLock()
		cond := sync.NewCond(&mu)
		s.Go("saves", func(a *schedtest.Actor) {
			a.Step("begin")
			savesResult(func() {
				switch form {
				case "nothing":
				case "Mutex.Unlock":
					mu.Unlock()
				case "deferred Mutex.Unlock":
					defer mu.Unlock()
				case "RWMutex.Unlock":
					rw.Unlock()
				case "deferred RWMutex.Unlock":
					defer rw.Unlock()
				case "RWMutex.RUnlock":
					read.RUnlock()
				case "deferred RWMutex.RUnlock":
					defer read.RUnlock()
				}
			})
			cond.Broadcast()
		})
		s.Go("other", func(a *schedtest.Actor) { a.Step("other") })
	}
	for name, cfg := range map[string]schedtest.ModelConfig{"optimized": {}, "reference": {Mode: schedtest.ModelReference}, "shared memory": {SharedMemory: true}} {
		var want schedtest.Stats
		for _, form := range []string{"nothing", "Mutex.Unlock", "deferred Mutex.Unlock", "RWMutex.Unlock", "deferred RWMutex.Unlock", "RWMutex.RUnlock", "deferred RWMutex.RUnlock"} {
			m, err := schedtest.CompileCaseWithConfig(cfg, form, release)
			if err != nil {
				t.Fatal(err)
			}
			got := m.Search(t, schedtest.Options{})
			if form == "nothing" {
				want = got
			} else if got != want {
				t.Errorf("%s, %s: %+v, want %+v", name, form, got, want)
			}
		}
	}
}

func BenchmarkSnapshot(b *testing.B) {
	for _, c := range readingCases {
		b.Run(c.name, func(b *testing.B) {
			for b.Loop() {
				m, err := schedtest.CompileCase(c, func(s *schedtest.Scenario, c readingCase) { c.setup(s) })
				if err != nil {
					b.Fatal(err)
				}
				if _, err := m.Explore(schedtest.Options{}); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func directiveConfig(shared bool, program string) schedtest.ModelConfig {
	fn := runtime.FuncForPC(reflect.ValueOf(snapshotprogram.Setup).Pointer())
	_, line := fn.FileLine(fn.Entry())
	program = strings.Replace(program, "//LINE", fmt.Sprintf("//line program.go:%d", line), 1)
	return schedtest.ModelConfig{SharedMemory: shared, Overlay: map[string][]byte{"program.go": []byte(program)}}
}
