package modeltest

import (
	"fmt"
	"math/rand/v2"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/modeltest/testdata/oldprogram"
)

// oldCase is a program with a function f that uses old, and calls of f. A
// line that ends in a number takes a lock. The variable tick has that number
// from the start of the line on, so old(tick) tells which lock old means.
type oldCase struct {
	name, code string
	// part numbers the programs that compile together. One that releases a
	// lock of an unknown field makes the interpreter save the values of all
	// programs in its part, and so does a function value that waits.
	part int
	runs []oldRun
}

// oldRun calls f. want lists the value that tick had at the lock for each
// time that an assert runs, with 0 for the start of f. An empty want is for a
// program that has an assert of its own.
type oldRun struct{ do, want string }

// oldDecls are the declarations that the programs share.
const oldDecls = `package oldprogram

import ("errors"; "sync"; "sync/atomic"; "time")
import "github.com/loov/schedtest"

// Setup is on the line that it has in the file.
func Setup(s *schedtest.Scenario) {
	s.Go("a", func(a *schedtest.Actor) {
		oldRun(a.Choose("case", COUNT))
		if turn != len(wants) {
			a.Fatalf("%d asserts ran, not %d", turn, len(wants))
		}
		a.Step("done")
	})
}

var _ = errors.New("")

// tick is the number of the line that took a lock last. wants holds the
// value that old(tick) must have at each assert, and turn counts them.
var (
	tick, turn int
	wants      []int
)

func want() int { return wants[turn-1] }
`

// oldTypes are the declarations that each program has a copy of. So an unlock
// in one program can release no lock of another one.
const oldTypes = `
type queue struct {
	mu, other sync.Mutex
	rw        sync.RWMutex
	cond      *sync.Cond
	next      *queue
	n         int
}
type key struct{ a int }
type list struct {
	cur, after *queue
	locks      []sync.Mutex
}

func (l *list) advance()              { l.cur = l.after }
func (l *list) look() int             { return l.cur.n }
func (l *list) skip()                 { l.advance() }
func (l *list) shard(k string) *queue { return l.cur }
func reset(l *list)                   { *l = list{cur: l.after} }

func use(f func())           { f() }
func keep(f func())          {}
func show(int)               {}
func take(mu *sync.Mutex)    { mu.Lock() }
func release(mu *sync.Mutex) { mu.Unlock() }

// chain returns n linked queues.
func chain(n int) *queue {
	q := &queue{n: 1}
	q.cond = sync.NewCond(&q.mu)
	if n > 1 {
		q.next = chain(n - 1)
	}
	return q
}

// held returns a queue that the caller of f holds the lock of.
func held() *queue {
	q := chain(1)
	q.mu.Lock()
	return q
}

// links returns a list with n locks. The caller of f holds the lock of after.
func links(n int) *list {
	return &list{cur: chain(1), after: held(), locks: make([]sync.Mutex, n)}
}

func wake(q *queue) {
	q.mu.Lock()
	q.n = 1
	q.cond.Broadcast()
	q.mu.Unlock()
}
`

var (
	oldMark = regexp.MustCompile(`(?m)^(.*) // (\d+)$`)
	oldDecl = regexp.MustCompile(`(?m)^(?:func|type|var) (\w+)`)
)

// compileOld loads the programs and returns their source.
func compileOld(t *testing.T, cases []oldCase) (schedtest.Machine[schedtest.ModelState], string) {
	t.Helper()
	var src, calls strings.Builder
	count := 0
	for i, c := range cases {
		code := oldTypes + oldMark.ReplaceAllString(c.code, "tick = $2; $1")
		code = strings.ReplaceAll(code, "//schedtest:assert old(tick)", "tick = 99; turn++\n//schedtest:assert old(tick)")
		var declared []string
		for _, m := range oldDecl.FindAllStringSubmatch(code, -1) {
			declared = append(declared, m[1])
		}
		rename := func(s string) string {
			for _, name := range declared {
				s = regexp.MustCompile(`(^|[^.\w])`+name+`\b`).ReplaceAllString(s, fmt.Sprintf("${1}%s%d", name, i))
			}
			return s
		}
		src.WriteString(rename(code) + "\n")
		for _, run := range c.runs {
			fmt.Fprintf(&calls, "case %d:\nwants = []int{%s}\n%s\n", count, strings.ReplaceAll(run.want, " ", ", "), rename(run.do))
			count++
		}
	}
	text := strings.Replace(oldDecls, "COUNT", fmt.Sprint(count), 1) + src.String() + "var _ time.Time\nvar _ atomic.Bool\nfunc oldRun(i int) {\nswitch i {\n" + calls.String() + "}\n}\n"
	m, err := schedtest.ModelConfig{Overlay: map[string][]byte{"old.go": []byte(text)}}.Compile(oldprogram.Setup)
	if err != nil {
		t.Fatal(err)
	}
	return m, text
}

// runOldCases runs the programs in the interpreter and wants no failure.
func runOldCases(t *testing.T, cases []oldCase) {
	t.Helper()
	m, _ := compileOld(t, cases)
	i := 0
	for _, c := range cases {
		for _, run := range c.runs {
			if err := runOld(m, i); err != nil {
				t.Errorf("%s: %s, want %q: %v\n%s", c.name, run.do, run.want, err, c.code)
			}
			i++
		}
	}
}

// runOld runs one case until the first actor is done. The other actors only
// go on while it waits.
func runOld(m schedtest.Machine[schedtest.ModelState], number int) error {
	state := m.Initial
	for m.Check(state) == nil {
		actor, label, n := 0, "", 0
		for ; actor < m.Actors && n == 0; actor++ {
			label, n = m.Offer(state, actor)
		}
		if label == "done" {
			return nil
		}
		if n == 0 {
			return fmt.Errorf("f does not return")
		}
		choice := schedtest.Choice{Actor: actor - 1, Label: label}
		if label == "case" {
			choice.Variant = number
		}
		state = m.Resume(state, choice)
	}
	return m.Check(state)
}

// TestOldPlace checks which lock old means, by its value.
func TestOldPlace(t *testing.T) {
	for part := range 3 {
		runOldCases(t, slices.DeleteFunc(slices.Clone(oldCases), func(c oldCase) bool { return c.part != part }))
	}
}

// spinDecl declares a lock that takes no lock of package sync.
const spinDecl = `
type spin struct{ taken atomic.Bool }
func (s *spin) Lock() {
	for !s.TryLock() {
	}
}
func (s *spin) TryLock() bool { return s.taken.CompareAndSwap(false, true) }
func (s *spin) Unlock()       { s.taken.Store(false) }
`

// TestOldMissing checks the reasons for old to have no value.
func TestOldMissing(t *testing.T) {
	const none = "old needs a sync.Mutex or sync.RWMutex, but the lock at old.go:HERE holds none"
	for _, tt := range []struct{ name, code, do, want string }{
		{"declared after the lock", `
func f(q *queue) {
	q.other.Lock() // here
	n := 1
	q.mu.Lock()
	q.mu.Unlock()
	//schedtest:assert old(n) == 1
	_ = n
}`, "f(chain(1))", "old(n) means another n after the lock at line HERE"},
		{"declared after the start", `
func f(q *queue) {
	n := 1
	q.mu.Lock()
	release(&q.mu)
	//schedtest:assert old(n) == 1
	_ = n
}`, "f(chain(1))", "old(n) means another n at the start of the function"},
		{"panic at the lock", `
func f(q *queue) {
	q.mu.Lock()
	q.next = q
	//schedtest:assert old(q.next.n) == 1
}`, "f(chain(1))", "old has no value from the last lock: runtime error: invalid memory address or nil pointer dereference"},
		{"panic at the start", `
func f(q *queue) {
	q.next = q
	q.mu.Lock()
	release(&q.mu)
	//schedtest:assert old(q.next.n) == 1
}`, "f(chain(1))", "old has no value from the start of the function: runtime error"},
		{"panic without locks", `
func f(q *queue) {
	q.next = q
	//schedtest:assert old(q.next.n) == 1
}`, "f(chain(1))", "runtime error: invalid memory address or nil pointer dereference"},
		{"spin lock", spinDecl + `
func f(s *spin, q *queue) {
	q.mu.Lock()
	s.Lock() // here
	//schedtest:assert old(q.n) == 1
}`, "f(new(spin), chain(1))", none},
		{"spin lock in an interface", spinDecl + `
func f(l sync.Locker, q *queue) {
	q.mu.Lock()
	l.Lock() // here
	//schedtest:assert old(q.n) == 1
}`, "f(new(spin), chain(1))", none},
		{"spin lock that tries", spinDecl + `
func f(s *spin, q *queue) {
	if s.TryLock() { // here
		//schedtest:assert old(q.n) == 1
	}
}`, "f(new(spin), chain(1))", none},
		{"spin lock after another function took a lock", spinDecl + `
func f(s *spin, q *queue) {
	q.mu.Lock()
	func() { q.other.Lock() }()
	s.Lock() // here
	//schedtest:assert old(q.n) == 1
}`, "f(new(spin), chain(1))", none},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m, text := compileOld(t, []oldCase{{name: tt.name, code: tt.code, runs: []oldRun{{tt.do, ""}}}})
			before, _, _ := strings.Cut(text, " // here")
			want := strings.ReplaceAll(tt.want, "HERE", fmt.Sprint(strings.Count(before, "\n")+1))
			if err := runOld(m, 0); err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("want %q, got %v", want, err)
			}
		})
	}
}

func choose[T any](r *rand.Rand, list []T) T { return list[r.IntN(len(list))] }

// TestOldPlaceSimple generates programs that take and release their locks in
// pairs, some of them under a condition, and checks which lock old means.
func TestOldPlaceSimple(t *testing.T) {
	names := []string{"q.mu", "q.other", "r.mu", "l.cur.mu", "all[i].mu", "locks[0]"}
	const count = 500
	var cases []oldCase
	for seed := range count {
		r := rand.New(rand.NewPCG(uint64(seed), 2))
		var before, after []string
		saved, last := 0, 0
		emit := func(text string) { before = append(before, text) }
		lock := func(name string) string {
			last++
			return fmt.Sprintf("%s.Lock() // %d\n", name, last)
		}
		order := r.Perm(len(names))
		around := false
		var leaves []string
		for _, i := range order[:2+r.IntN(3)] {
			if around {
				break // rw is free only once
			}
			name := names[i]
			switch cond := choose(r, []string{"c", "!c", "d", "q != r", "r == q"}); r.IntN(6) {
			case 0: // held at the assert
				emit(lock(name))
				saved = last
				if r.IntN(2) == 0 {
					emit("defer " + name + ".Unlock()\n")
				} else {
					after = append(after, name+".Unlock()\n")
				}
			case 1:
				emit(lock(name) + "_ = l.look()\n" + name + ".Unlock()\n")
			case 2:
				emit("if " + cond + " {\n" + lock(name) + name + ".Unlock()\n}\n")
			case 3:
				emit("for range n {\n" + lock(name) + name + ".Unlock()\n}\n")
			case 4: // a second lock under a condition, around another one
				emit("if " + cond + " {\n" + lock(name) + "}\n")
				emit(lock("rw"))
				saved = last
				emit("if " + cond + " {\n" + name + ".Unlock()\n}\n")
				after = append(after, "rw.Unlock()\n")
				around = true
			case 5:
				leaves = append(leaves, cond)
				emit(lock(name) + "if " + cond + " {\n" + name + ".Unlock()\nreturn\n}\n" + name + ".Unlock()\n")
			}
		}
		slices.Reverse(after)
		code := "func f(rw *sync.RWMutex, q, r *queue, l *list, all []*queue, locks []sync.Mutex, i, n int, c, d bool) {\n" + strings.Join(before, "") +
			"//schedtest:assert old(tick) == want()\n" + strings.Join(after, "") + "}\n"
		var runs []oldRun
		for range 2 {
			c, d, want := r.IntN(2) == 0, r.IntN(2) == 0, fmt.Sprint(saved)
			for _, cond := range leaves {
				if cond == "q != r" || cond == "c" && c || cond == "!c" && !c || cond == "d" && d {
					want = "" // f returns before the assert
				}
			}
			do := fmt.Sprintf("f(new(sync.RWMutex), chain(1), chain(1), links(1), []*queue{chain(1), chain(1)}, make([]sync.Mutex, 1), %d, %d, %t, %t)", r.IntN(2), r.IntN(3), c, d)
			runs = append(runs, oldRun{do, want})
		}
		cases = append(cases, oldCase{name: fmt.Sprintf("seed %d", seed), code: code, runs: runs})
	}
	runOldCases(t, cases)
}

// oldCases are the cases of TestOldPlace.
var oldCases = []oldCase{
	{name: "entry", code: `
func f(q *queue) {
	q.n++
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1))", "0"}}},
	{name: "lock", code: `
func f(q *queue) {
	q.n++
	q.mu.Lock() // 1
	q.n++
	//schedtest:assert old(tick) == want()
	q.mu.Unlock()
}`, runs: []oldRun{{"f(chain(1))", "1"}}},
	{name: "released", code: `
func f(q *queue) {
	q.mu.Lock() // 1
	q.n++
	q.mu.Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1))", "0"}}},
	{name: "second lock", code: `
func f(q *queue) {
	q.mu.Lock()    // 1
	q.other.Lock() // 2
	q.n++
	//schedtest:assert old(tick) == want()
	q.other.Unlock()
	q.mu.Unlock()
}`, runs: []oldRun{{"f(chain(1))", "2"}}},
	{name: "second lock released", code: `
func f(q *queue) {
	q.mu.Lock()    // 1
	q.other.Lock() // 2
	q.other.Unlock()
	q.n++
	//schedtest:assert old(tick) == want()
	q.mu.Unlock()
}`, runs: []oldRun{{"f(chain(1))", "1"}}},
	{name: "wait", code: `
func f(q *queue) {
	q.mu.Lock() // 1
	for q.n == 0 {
		q.cond.Wait() // 2
	}
	q.n--
	//schedtest:assert old(tick) == want()
	q.mu.Unlock()
}`, runs: []oldRun{{"f(chain(1))", "1"}, {"q := chain(1); q.n = 0; go wake(q); f(q)", "2"}}},
	{name: "deferred", code: `
func f(q *queue) {
	q.mu.Lock() // 1
	defer q.mu.Unlock()
	q.n++
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1))", "1"}}},
	{name: "one path", code: `
func f(q *queue) {
	if q.n > 0 {
		q.mu.Lock() // 1
	}
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1))", "1"}, {"q := chain(1); q.n = 0; f(q)", "0"}}},
	{name: "shadowed name", code: `
func f(q, other *queue) {
	q.mu.Lock() // 1
	{
		q := other
		q.mu.Lock() // 2
		q.n++
		q.mu.Unlock()
	}
	q.n++
	//schedtest:assert old(tick) == want()
	q.mu.Unlock()
}`, runs: []oldRun{{"f(chain(1), chain(1))", "1"}}},
	{name: "shadowed by a loop", code: `
func f(q *queue, all []*queue) {
	q.mu.Lock() // 1
	for _, q := range all {
		q.mu.Lock() // 2
		q.mu.Unlock()
	}
	q.n++
	//schedtest:assert old(tick) == want()
	q.mu.Unlock()
}`, runs: []oldRun{{"f(chain(1), []*queue{chain(1), chain(1)})", "1"}}},
	{name: "shadowed by a parameter", code: `
func f(q *queue) {
	q.mu.Lock() // 1
	func(q *queue) {
		q.n++
	}(q.next)
	q.n++
	//schedtest:assert old(tick) == want()
	q.mu.Unlock()
}`, runs: []oldRun{{"f(chain(2))", "1"}}},
	{name: "reassigned", code: `
func f(q *queue) {
	first := q
	q.mu.Lock() // 1
	q = q.next
	q.mu.Lock() // 2
	q.mu.Unlock()
	first.n++
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(2))", "1"}}},
	{name: "reassigned and released", code: `
func f(q *queue) {
	first := q
	q.mu.Lock() // 1
	q = q.next
	first.mu.Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(2))", "0"}}},
	{name: "reassigned field", code: `
func f(q, other *queue) {
	q.next.mu.Lock() // 1
	q.next = other
	q.next.mu.Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(2), held())", "1"}, {"q := chain(2); f(q, q.next)", "0"}}},
	{name: "reassigned through a pointer", code: `
func f(q *queue, advance func(**queue)) {
	q.mu.Lock() // 1
	advance(&q)
	q.mu.Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1), func(**queue) {})", "0"}, {"q := held(); q.next = held(); q.mu.Unlock(); f(q, func(p **queue) { *p = (*p).next })", "1"}}},
	{name: "reassigned element", code: `
func f(all []*queue, i int) {
	all[i].mu.Lock() // 1
	i++
	all[i].mu.Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"q := chain(1); f([]*queue{q, q}, 0)", "0"}, {"f([]*queue{chain(1), held()}, 0)", "1"}}},
	{name: "address of a mutex", code: `
func f() {
	var mu sync.Mutex
	n := 0
	cond := sync.NewCond(&mu)
	mu.Lock() // 1
	n++
	_ = &mu
	mu.Unlock()
	//schedtest:assert old(tick) == want()
	cond.Signal()
}`, runs: []oldRun{{"f()", "0"}}},
	{name: "hand over hand", code: `
func f(q *queue) {
	q.mu.Lock() // 1
	for q.next != nil {
		next := q.next
		next.mu.Lock() // 2
		q.mu.Unlock()
		q = next
		q.n++
		//schedtest:assert old(tick) == want()
	}
	q.mu.Unlock()
}`, runs: []oldRun{{"f(chain(3))", "2 2"}}},
	{name: "all of a slice", code: `
func f(all []*queue) {
	for _, q := range all {
		q.mu.Lock() // 1
		q.n++
		//schedtest:assert old(tick) == want()
	}
	for _, q := range all {
		q.mu.Unlock()
	}
}`, runs: []oldRun{{"f([]*queue{chain(1), chain(1)})", "1 1"}}},
	{name: "released by another name", code: `
func f(q *queue) {
	same := q
	q.mu.Lock() // 1
	same.mu.Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1))", "0"}}},
	{name: "released by a pointer to the mutex", code: `
func f(q *queue) {
	mu := &q.mu
	q.mu.Lock() // 1
	mu.Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1))", "0"}}},
	{name: "caller's lock released", code: `
func f(q *queue) {
	q.mu.Lock() // 1
	q.other.Unlock()
	q.n++
	//schedtest:assert old(tick) == want()
	q.mu.Unlock()
}`, runs: []oldRun{{"q := chain(1); q.other.Lock(); f(q)", "1"}}},
	{name: "conditional second lock", code: `
func f(q, to *queue) {
	if q != to {
		to.mu.Lock() // 1
	}
	q.mu.Lock() // 2
	if q != to {
		to.mu.Unlock()
	}
	q.n++
	//schedtest:assert old(tick) == want()
	q.mu.Unlock()
}`, runs: []oldRun{{"f(chain(1), chain(1))", "2"}, {"q := chain(1); f(q, q)", "2"}}},
	{name: "released by another name also locked", code: `
func f(q *queue, cond bool) {
	r := q
	if cond {
		r.mu.Lock() // 1
		r.n++
		r.mu.Unlock()
	}
	q.mu.Lock() // 2
	q.n++
	r.mu.Unlock()
	q.n++
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1), true)", "0"}, {"f(chain(1), false)", "0"}}},
	{name: "released by a parameter also locked", code: `
func f(q, r *queue, cond bool) {
	if cond {
		r.mu.Lock() // 1
		r.mu.Unlock()
	}
	q.mu.Lock() // 2
	r.mu.Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"q := chain(1); f(q, q, true)", "0"}, {"f(chain(1), held(), false)", "2"}}},
	{name: "released by a field copy also locked", code: `
type holder struct{ q *queue }

func f(q *queue, cond bool) {
	h := holder{q}
	if cond {
		h.q.mu.Lock() // 1
		h.q.mu.Unlock()
	}
	q.mu.Lock() // 2
	h.q.mu.Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1), true)", "0"}, {"f(chain(1), false)", "0"}}},
	{name: "conditionally released by another name also locked", code: `
func f(q *queue, cond bool) {
	r := q
	if cond {
		r.mu.Lock() // 1
		r.mu.Unlock()
	}
	q.mu.Lock() // 2
	if cond {
		r.mu.Unlock()
	}
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1), true)", "0"}, {"f(chain(1), false)", "2"}}},
	{name: "released by another name in a loop", code: `
func f(q *queue, n int) {
	r := q
	for range n {
		r.mu.Lock() // 1
		r.mu.Unlock()
	}
	q.mu.Lock() // 2
	r.mu.Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1), 2)", "0"}, {"f(chain(1), 0)", "0"}}},
	{name: "deferred release by another name also locked", code: `
func f(q *queue, cond bool) {
	r := q
	if cond {
		r.mu.Lock() // 1
		r.mu.Unlock()
	}
	q.mu.Lock() // 2
	defer r.mu.Unlock()
	q.n++
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1), true)", "2"}, {"f(chain(1), false)", "2"}}},
	{name: "earlier conditional lock", code: `
func f(q *queue) {
	if q.n > 0 {
		q.mu.Lock() // 1
	}
	if q.n > 0 {
		q.mu.Unlock()
	}
	q.mu.Lock() // 2
	q.mu.Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1))", "0"}}},
	{name: "element", code: `
func f(all [4]queue, key string) {
	all[len(key)%4].mu.Lock() // 1
	all[len(key)%4].mu.Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{`f([4]queue{}, "ab")`, "0"}}},
	{name: "result of a call", code: `
func f(find func(string) *queue, key string) {
	find(key).mu.Lock() // 1
	find(key).mu.Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{`q := chain(1); f(func(string) *queue { return q }, "")`, "0"}}},
	{name: "two results of a call", code: `
func f(pick func() *queue, more bool) {
	pick().mu.Lock() // 1
	if more {
		pick().mu.Lock() // 2
		pick().mu.Unlock()
		pick().mu.Unlock()
	} else {
		pick().mu.Unlock()
	}
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"q := chain(1); f(func() *queue { return q }, false)", "0"}, {"all := []*queue{chain(1), held()}; f(func() *queue { q := all[0]; all = all[1:]; return q }, false)", "1"}, {"q, r := chain(1), chain(1); all := []*queue{q, r, q, r}; f(func() *queue { q := all[0]; all = all[1:]; return q }, true)", "0"}}},
	{name: "read lock twice", code: `
func f(q *queue) {
	q.rw.RLock() // 1
	q.rw.RLock() // 2
	q.rw.RUnlock()
	//schedtest:assert old(tick) == want()
	q.rw.RUnlock()
}`, runs: []oldRun{{"f(chain(1))", "1"}}},
	{name: "read lock twice, both released", code: `
func f(q *queue) {
	q.rw.RLock() // 1
	q.rw.RLock() // 2
	q.rw.RUnlock()
	q.rw.RUnlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1))", "0"}}},
	{name: "read lock in a loop", code: `
func f(q *queue) {
	for range q.n {
		q.rw.RLock() // 1
	}
	for range q.n {
		q.rw.RUnlock()
	}
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1))", "0"}, {"q := chain(1); q.n = 2; f(q)", "0"}}},
	{name: "read or write lock", code: `
func f(q *queue, write bool) {
	if write {
		q.rw.Lock() // 1
	} else {
		q.rw.RLock() // 2
	}
	if write {
		q.rw.Unlock()
	} else {
		q.rw.RUnlock()
	}
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1), true)", "0"}, {"f(chain(1), false)", "0"}}},
	{name: "old names a field like a variable", code: `
func f(q *queue) {
	n := 1
	q.n += n
	//schedtest:assert q.n == old(q.n)+n
}`, runs: []oldRun{{"f(chain(1))", ""}}},
	{name: "wait under a lock of the caller", code: `
func f(q *queue, r *sync.Mutex) {
	r.Lock() // 1
	for q.n == 0 {
		q.cond.Wait() // 2
	}
	r.Unlock()
	q.n++
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"q := chain(1); f(q, &q.other)", "0"}, {"q := held(); q.n = 0; go wake(q); f(q, &q.other)", "2"}}},
	{name: "wait under both locks", code: `
func f(q *queue, r *sync.Mutex) {
	r.Lock() // 1
	for q.n == 0 {
		q.cond.Wait() // 2
	}
	q.n++
	//schedtest:assert old(tick) == want()
	r.Unlock()
}`, runs: []oldRun{{"q := chain(1); f(q, &q.other)", "1"}, {"q := held(); q.n = 0; go wake(q); f(q, &q.other)", "2"}, {"q := chain(1); q.n = 0; go wake(q); f(q, &q.mu)", "2"}}},
	{name: "wait and release", code: `
func newQueue() *queue {
	q := &queue{}
	q.cond = sync.NewCond(&q.mu)
	return q
}
func f(q *queue) {
	q.mu.Lock() // 1
	for q.n == 0 {
		q.cond.Wait() // 2
	}
	q.mu.Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"q := newQueue(); q.n = 1; f(q)", "0"}, {"q := newQueue(); go wake(q); f(q)", "0"}}},
	{name: "wait in a loop of critical sections", code: `
func f(q *queue) {
	for range 2 {
		q.mu.Lock()   // 1
		q.cond.Wait() // 2
		q.mu.Unlock()
		q.mu.Lock() // 3
		q.n++
		//schedtest:assert old(tick) == want()
		q.mu.Unlock()
	}
}`, runs: []oldRun{{"q := chain(1); go wake(q); go wake(q); f(q)", "3 3"}}},
	{name: "released by a literal", code: `
func f(q *queue) {
	q.mu.Lock() // 1
	unlock := func() { q.mu.Unlock() }
	unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1))", "0"}}},
	{name: "released by a method value", code: `
func f(q *queue) {
	q.mu.Lock() // 1
	unlock := q.mu.Unlock
	unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1))", "0"}}},
	{name: "released by a copy of a literal", code: `
func f(q *queue) {
	q.mu.Lock() // 1
	var unlock = func() { q.mu.Unlock() }
	again := unlock
	again()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1))", "0"}}},
	{name: "released through a field", code: `
type scope struct{ done func() }

func f(q *queue) {
	q.mu.Lock() // 1
	s := scope{done: func() { q.mu.Unlock() }}
	s.done()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1))", "0"}}},
	{name: "taken by a literal", code: `
func f(q *queue) {
	lock := func() { q.mu.Lock() } // 1
	lock()
	//schedtest:assert old(tick) == want()
	q.mu.Unlock()
}`, runs: []oldRun{{"f(chain(1))", "0"}}},
	{name: "one of two literals", code: `
func f(q *queue) {
	q.mu.Lock() // 1
	leave := func() {}
	if q.n > 0 {
		leave = q.mu.Unlock
	}
	leave()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1))", "0"}, {"q := chain(1); q.n = 0; f(q)", "1"}}},
	{name: "passed literal", code: `
func f(q *queue) {
	q.mu.Lock() // 1
	use(func() { q.mu.Unlock() })
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1))", "0"}}},
	{name: "passed method value", code: `
func f(q *queue) {
	q.mu.Lock() // 1
	use(q.mu.Unlock)
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1))", "0"}}},
	{name: "passed variable", code: `
func f(q *queue) {
	q.mu.Lock() // 1
	unlock := func() { q.mu.Unlock() }
	use(unlock)
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1))", "0"}}},
	{name: "function computed for defer", code: `
func f(q *queue) {
	defer func() func() {
		q.mu.Lock() // 1
		return q.mu.Unlock
	}()()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1))", "0"}}},
	{name: "argument of defer", code: `
func f(q *queue) {
	defer show(func() int { q.mu.Lock(); return 1 }()) // 1
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1))", "0"}}},
	{name: "argument of go", code: `
func f(q *queue) {
	go show(func() int { q.mu.Lock(); return 1 }()) // 1
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1))", "0"}}},
	{name: "reassigned by a literal", code: `
func f(q *queue) {
	q.mu.Lock() // 1
	next := func() { q = q.next }
	next()
	q.mu.Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"q := chain(1); q.next = held(); f(q)", "1"}, {"q := chain(1); q.next = q; f(q)", "0"}}},
	{name: "wait in a literal", code: `
func f(q *queue) {
	wait := func() { q.cond.Wait() } // 1
	wait()
	q.mu.Unlock()
	q.mu.Lock() // 2
	q.mu.Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"q := held(); go wake(q); f(q)", "0"}}},
	{name: "literal called on the spot", code: `
func f(q *queue) {
	q.mu.Lock() // 1
	func() { q.mu.Unlock() }()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1))", "0"}}},
	{name: "literal as an iterator", code: `
func f(q *queue) {
	q.mu.Lock() // 1
	all := func(yield func() bool) { q.mu.Unlock() }
	for range all {
	}
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1))", "0"}}},
	{name: "list of functions", code: `
func f(q *queue) {
	drops := []func(){q.mu.Unlock}
	q.mu.Lock() // 1
	drops[0]()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1))", "0"}}},
	{name: "range over functions", code: `
func f(q *queue) {
	q.mu.Lock() // 1
	for _, drop := range []func(){q.mu.Unlock} {
		drop()
	}
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1))", "0"}}},
	{name: "appended function", code: `
func f(q *queue) {
	var drops []func()
	drops = append(drops, q.mu.Unlock)
	q.mu.Lock() // 1
	drops[0]()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1))", "0"}}},
	{name: "wrapped function", code: `
func f(q *queue) {
	drop := sync.OnceFunc(q.mu.Unlock)
	q.mu.Lock() // 1
	drop()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1))", "0"}}},
	{name: "function from a literal", code: `
func f(q *queue) {
	mk := func() (func(), int) { return q.mu.Unlock, 1 }
	drop, _ := mk()
	q.mu.Lock() // 1
	drop()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1))", "0"}}},
	{name: "function in a passed struct", code: `
func f(q *queue) {
	q.mu.Lock() // 1
	func(j struct{ drop func() }) { j.drop() }(struct{ drop func() }{q.mu.Unlock})
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1))", "0"}}},
	{name: "read unlock in a function value", code: `
func f(q *queue) {
	q.rw.RLock() // 1
	q.rw.RLock() // 2
	use(func() { q.rw.RUnlock() })
	q.rw.RUnlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1))", "0"}}},
	{name: "lock after a function value", code: `
func f(q *queue) {
	add := func() { q.mu.Lock(); q.n++; q.mu.Unlock() } // 1
	add()
	q.mu.Lock() // 2
	q.n++
	//schedtest:assert old(tick) == want()
	q.mu.Unlock()
}`, runs: []oldRun{{"f(chain(1))", "2"}}},
	{name: "both released after a function value", code: `
func f(q *queue) {
	add := func() { q.mu.Lock(); q.n++; q.mu.Unlock() } // 1
	add()
	q.mu.Lock() // 2
	q.mu.Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1))", "0"}}},
	{name: "on another goroutine", code: `
func f(q *queue, group *sync.WaitGroup) {
	add := func() { q.mu.Lock(); q.n++; q.mu.Unlock() } // 1
	go add()
	go func() { add() }()
	group.Go(add)
	time.AfterFunc(time.Second, func() { add() })
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1), new(sync.WaitGroup))", "0"}}},
	{name: "function value on another path", code: `
func f(q *queue) {
	drop := func() { q.mu.Unlock() }
	if q.n > 0 {
		drop()
		return
	}
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"q := chain(1); q.n = 0; f(q)", "0"}}},
	{name: "deferred variable", code: `
func f(q *queue) {
	q.mu.Lock() // 1
	unlock := func() { q.mu.Unlock() }
	defer unlock()
	q.n++
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1))", "1"}}},
	{name: "deferred method value", code: `
func f(q *queue) {
	q.mu.Lock() // 1
	unlock := q.mu.Unlock
	defer unlock()
	q.n++
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1))", "1"}}},
	{name: "called after the assert", code: `
func f(q *queue) {
	q.mu.Lock() // 1
	unlock := func() { q.mu.Unlock() }
	q.n++
	//schedtest:assert old(tick) == want()
	unlock()
}`, runs: []oldRun{{"f(chain(1))", "1"}}},
	{name: "called before a return", code: `
func f(q *queue) {
	q.mu.Lock() // 1
	unlock := func() { q.mu.Unlock() }
	if q.n > 3 {
		unlock()
		return
	}
	q.n++
	//schedtest:assert old(tick) == want()
	unlock()
}`, runs: []oldRun{{"f(chain(1))", "1"}}},
	{name: "returned", code: `
func f(q *queue) func() {
	q.mu.Lock() // 1
	q.n++
	//schedtest:assert old(tick) == want()
	return func() { q.mu.Unlock() }
}`, runs: []oldRun{{"f(chain(1))", "1"}}},
	{name: "kept for later", code: `
func f(q *queue, later []func()) []func() {
	q.mu.Lock() // 1
	later = append(later, q.mu.Unlock)
	q.n++
	//schedtest:assert old(tick) == want()
	return later
}`, runs: []oldRun{{"f(chain(1), nil)", "1"}}},
	{name: "balanced literals", part: 2, code: `
func f(q *queue, group *sync.WaitGroup) {
	n := 0
	add := func() {
		q.mu.Lock() // 1
		defer q.mu.Unlock()
		n++
	}
	add()
	use(add)
	use(func() {
		if !q.mu.TryLock() { // 2
			return
		}
		defer func() { q.mu.Unlock() }()
		n++
	})
	group.Go(func() { q.mu.Lock(); q.cond.Wait(); q.mu.Unlock() }) // 3
	time.AfterFunc(time.Second, q.mu.Unlock)
	func() { q.mu.Lock(); n++; q.mu.Unlock() }() // 4
	n++
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1), new(sync.WaitGroup))", "0"}}},
	{name: "balanced literal registered under the lock", code: `
func f(q *queue) {
	q.mu.Lock()                                        // 1
	keep(func() { q.mu.Lock(); q.n++; q.mu.Unlock() }) // 2
	q.n++
	//schedtest:assert old(tick) == want()
	q.mu.Unlock()
}`, runs: []oldRun{{"f(chain(1))", "1"}}},
	{name: "recursive literal", code: `
func f(q *queue) {
	var visit func(q *queue)
	visit = func(q *queue) {
		q.mu.Lock() // 1
		q.n++
		q.mu.Unlock()
		if q.next != nil {
			visit(q.next)
		}
	}
	visit(q)
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(2))", "0"}}},
	{name: "recursive literal that unlocks", code: `
func f(q *queue) {
	var drop func(n int)
	drop = func(n int) {
		if n > 0 {
			drop(n - 1)
			return
		}
		q.mu.Unlock()
	}
	q.mu.Lock() // 1
	drop(3)
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1))", "0"}}},
	{name: "inside a literal", code: `
func f(q *queue) {
	unlock := func() { q.mu.Unlock() }
	use(func() {
		q.mu.Lock() // 1
		defer unlock()
		q.n++
		//schedtest:assert old(tick) == want()
	})
}`, runs: []oldRun{{"f(chain(1))", "1"}}},
	{name: "try lock", code: `
func f(q *queue) {
	if !q.mu.TryLock() { // 1
		return
	}
	//schedtest:assert old(tick) == want()
	q.mu.Unlock()
}`, runs: []oldRun{{"f(chain(1))", "1"}}},
	{name: "try lock released", code: `
func f(q *queue) {
	if q.n > 0 && !q.mu.TryLock() || q.n == 0 { // 1
		return
	}
	q.mu.Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1))", "0"}}},
	{name: "type that the code cannot name", code: `
type size struct{ n int }

func f(size size) {
	//schedtest:assert size == old(size)
}`, runs: []oldRun{{"f(size{1})", ""}}},
	{name: "type of the function", code: `
func f() {
	type size struct{ n int }
	var s size
	var mu sync.Mutex
	mu.Lock()
	s.n++
	//schedtest:assert s != old(s)
}`, runs: []oldRun{{"f()", ""}}},
	{name: "imported type", code: `
func f[T any](d time.Duration) {
	//schedtest:assert d == old(d)
}`, runs: []oldRun{{"f[int](time.Second)", ""}}},
	{name: "two names in turn", code: `
func f(q *queue) {
	r := q
	r.mu.Lock() // 1
	q.mu.Unlock()
	q.mu.Lock() // 2
	r.mu.Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1))", "0"}}},
	{name: "two names in turn in a loop", code: `
func f(q, r *queue, n int) {
	for range n {
		r.mu.Lock() // 1
		q.mu.Unlock()
	}
	q.mu.Lock() // 2
	r.mu.Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"q := chain(1); f(q, q, 0)", "0"}, {"q := chain(1); f(q, q, 1)", "0"}, {"f(held(), chain(1), 1)", "2"}}},
	{name: "copy of a slice", part: 1, code: `
func f(l *list) {
	locks := l.locks
	locks[0].Lock() // 1
	l.locks[0].Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(links(4))", "0"}}},
	{name: "part of a slice", part: 1, code: `
func f(l *list) {
	l.locks[1:][0].Lock() // 1
	l.locks[1].Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(links(4))", "0"}}},
	{name: "range over a slice", part: 1, code: `
func f(l *list) {
	for i := range l.locks {
		l.locks[i].Lock() // 1
	}
	l.locks[0].Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(links(2))", "1"}, {"f(links(1))", "0"}}},
	{name: "explicit dereference", code: `
func f(q *queue) {
	p := &q.mu
	(*p).Lock() // 1
	q.mu.Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1))", "0"}}},
	{name: "locker", code: `
func f(q *queue) {
	var p sync.Locker = &q.mu
	p.Lock() // 1
	q.mu.Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1))", "0"}}},
	{name: "read side of a lock", code: `
func f(q *queue) {
	q.rw.RLocker().Lock() // 1
	q.rw.RUnlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1))", "0"}}},
	{name: "element and its subscript change together", code: `
func f(q *queue, all []*queue, i int) {
	q.mu.Lock() // 1
	all[i], i = q, 1-i
	all[i].mu.Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"q := chain(1); f(q, []*queue{nil, q}, 0)", "0"}, {"f(chain(1), []*queue{nil, held()}, 0)", "1"}}},
	{name: "mutex around another one", code: `
type outer struct{ q *queue }

func (o outer) Lock()   { o.q.mu.Lock() }
func (o outer) Unlock() { o.q.mu.Unlock() }
func f(o outer, q *queue) {
	o.Lock() // 1
	q.mu.Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"q := chain(1); f(outer{q}, q)", "0"}, {"f(outer{chain(1)}, held())", "1"}}},
	{name: "two keys of a struct type", code: `
func f(m map[key]*queue) {
	m[key{1}].mu.Lock() // 1
	m[key{2}].mu.Lock() // 2
	m[key{1}].mu.Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(map[key]*queue{{1}: chain(1), {2}: chain(1)})", "2"}}},
	{name: "one key of a struct type", code: `
func f(m map[key]*queue) {
	m[key{1}].mu.Lock() // 1
	m[key{1}].mu.Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(map[key]*queue{{1}: chain(1)})", "0"}}},
	{name: "released under a missing condition", code: `
func f(q, to *queue) {
	q.mu.Lock() // 1
	if q != to {
		to.mu.Lock() // 2
	}
	to.mu.Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"q := chain(1); f(q, q)", "0"}, {"f(chain(1), chain(1))", "1"}}},
	{name: "released under another condition", code: `
func f(q, to *queue, c bool) {
	q.mu.Lock() // 1
	if q != to {
		to.mu.Lock() // 2
	}
	if c {
		to.mu.Unlock()
	}
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1), chain(1), true)", "1"}, {"f(chain(1), chain(1), false)", "2"}, {"q := chain(1); f(q, q, true)", "0"}, {"q := chain(1); f(q, q, false)", "1"}}},
	{name: "released under a changed condition", code: `
func f(q, to *queue, c bool) {
	q.mu.Lock() // 1
	if c {
		to.mu.Lock() // 2
	}
	c = !c
	if c {
		to.mu.Unlock()
	}
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1), chain(1), true)", "2"}, {"q := chain(1); f(q, q, false)", "0"}, {"f(chain(1), held(), false)", "1"}}},
	{name: "released under the opposite condition", code: `
func f(q, to *queue) {
	q.mu.Lock() // 1
	if to != q {
		to.mu.Lock() // 2
	}
	if q == to {
	} else {
		to.mu.Unlock()
	}
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1), chain(1))", "1"}, {"q := chain(1); f(q, q)", "1"}}},
	{name: "released in the same case", code: `
func f(q, to *queue, kind int) {
	q.mu.Lock() // 1
	switch kind {
	case 1:
		to.mu.Lock() // 2
	}
	q.n++
	switch kind {
	case 1:
		to.mu.Unlock()
	}
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1), chain(1), 1)", "1"}, {"f(chain(1), chain(1), 0)", "1"}}},
	{name: "condition on a field", code: `
func f(q *queue) {
	if q.next != nil {
		q.next.mu.Lock() // 1
	}
	q.mu.Lock() // 2
	if q.next != nil {
		q.next.mu.Unlock()
	}
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(2))", "2"}, {"f(chain(1))", "2"}}},
	{name: "field that a method changes", code: `
func f(l *list) {
	l.cur.mu.Lock() // 1
	l.advance()
	l.cur.mu.Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(links(1))", "1"}, {"l := links(1); l.after = l.cur; f(l)", "0"}}},
	{name: "field that a method changes through another", code: `
func f(l *list) {
	l.cur.mu.Lock() // 1
	l.skip()
	l.cur.mu.Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(links(1))", "1"}, {"l := links(1); l.after = l.cur; f(l)", "0"}}},
	{name: "field that a call can change", code: `
func f(l *list, next func()) {
	l.cur.mu.Lock() // 1
	next()
	l.cur.mu.Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(links(1), func() {})", "0"}, {"l := links(1); f(l, func() { l.advance() })", "1"}}},
	{name: "field that another actor can change", code: `
func f(l *list, done chan int) {
	l.cur.mu.Lock() // 1
	<-done
	l.cur.mu.Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"done := make(chan int, 1); done <- 1; f(links(1), done)", "0"}, {"l, done := links(1), make(chan int); go func() { l.advance(); done <- 1 }(); f(l, done)", "1"}}},
	{name: "field that a function gets the address of", code: `
func move(q **queue) { *q = (*q).next }
func f(l *list) {
	l.cur.mu.Lock() // 1
	move(&l.cur)
	l.cur.mu.Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"l := links(1); l.cur.next = l.after; f(l)", "1"}, {"l := links(1); l.cur.next = l.cur; f(l)", "0"}}},
	{name: "struct that a function replaces", code: `
func f(l *list) {
	l.cur.mu.Lock() // 1
	reset(l)
	l.cur.mu.Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(links(1))", "1"}, {"l := links(1); l.after = l.cur; f(l)", "0"}}},
	{name: "struct that a write replaces", code: `
func f(l *list) {
	l.cur.mu.Lock() // 1
	*l = list{cur: l.after}
	l.cur.mu.Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(links(1))", "1"}, {"l := links(1); l.after = l.cur; f(l)", "0"}}},
	{name: "struct variable that a literal assigns", code: `
type holder struct{ q *queue }

func f(q, r *queue) {
	h := holder{q}
	swap := func() { h = holder{r} }
	h.q.mu.Lock() // 1
	swap()
	h.q.mu.Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"q := chain(1); f(q, q)", "0"}, {"f(chain(1), held())", "1"}}},
	{name: "pointer to the pointer", code: `
func f(q, other *queue) {
	p := &q
	q.mu.Lock() // 1
	*p = other
	q.mu.Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"q := chain(1); f(q, q)", "0"}, {"f(chain(1), held())", "1"}}},
	{name: "guard released in between", code: `
func f(l *list, q *queue) {
	q.mu.Lock()     // 1
	l.cur.mu.Lock() // 2
	q.mu.Unlock()
	q.mu.Lock() // 3
	l.cur.mu.Unlock()
	q.mu.Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(links(1), chain(1))", "0"}}},
	{name: "call that changes nothing", code: `
func f(l *list) {
	l.cur.mu.Lock() // 1
	l.cur.n = l.look() + len(l.locks)
	l.cur.mu.Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(links(1))", "0"}}},
	{name: "call that changes another field", code: `
func f(l *list, q *queue) {
	q.next.mu.Lock() // 1
	l.advance()
	q.next.mu.Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(links(1), chain(2))", "0"}}},
	{name: "mutex of a package variable", code: `
var global sync.Mutex

func f(work func(), b []int32) {
	global.Lock() // 1
	work()
	b[0] = 1
	global.Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(func() {}, make([]int32, 1))", "0"}}},
	{name: "lock of a condition variable", part: 1, code: `
func f(q *queue, work func()) {
	q.cond.L.Lock() // 1
	work()
	q.cond.L.Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1), func() {})", "0"}}},
	{name: "result of a method", code: `
func f(l *list, k string) {
	l.shard(k).mu.Lock() // 1
	_ = l.look()
	l.shard(k).mu.Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{`f(links(1), "")`, "0"}}},
	{name: "subscript with a call around a loop", part: 1, code: `
func f(l *list, k string, xs []int) {
	l.locks[len(k)%4].Lock() // 1
	for i := range xs {
		_ = i
	}
	l.locks[len(k)%4].Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{`f(links(4), "abc", []int{1, 2})`, "0"}}},
	{name: "next lock before the variable moves", code: `
func f(q *queue) {
	q.mu.Lock() // 1
	for q.next != nil {
		q.next.mu.Lock() // 2
		q.mu.Unlock()
		q = q.next
		//schedtest:assert old(tick) == want()
	}
	q.mu.Unlock()
}`, runs: []oldRun{{"f(chain(3))", "2 2"}}},
	{name: "released after the variable moves", code: `
func f(q *queue) {
	q.mu.Lock() // 1
	first, second := q, q.next
	q, second = second, q
	first.mu.Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(2))", "0"}}},
	{name: "dereferenced and not", code: `
func f(p *sync.Mutex, q *queue) {
	p.Lock() // 1
	(*p).Unlock()
	q.mu.Lock() // 2
	(&(*q).mu).Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(new(sync.Mutex), chain(1))", "0"}}},
	{name: "variable of a type switch", code: `
func f(all []any) {
	for _, x := range all {
		switch q := x.(type) {
		case *queue:
			q.mu.Unlock()
			q.mu.Lock() // 1
		}
	}
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f([]any{held()})", "1"}, {"f(nil)", "0"}}},
	{name: "too many conditions", code: `
func f(q *queue, a, b, c, d, e, g, h, i, j, k, l, m bool) {
	if a {
		q.n++
	}
	if b {
		q.n++
	}
	if c {
		q.n++
	}
	if d {
		q.n++
	}
	if e {
		q.n++
	}
	if g {
		q.n++
	}
	if h {
		q.n++
	}
	if i {
		q.n++
	}
	if j {
		q.n++
	}
	if k {
		q.n++
	}
	if l {
		q.n++
	}
	if m {
		q.n++
	}
	if a {
		q.n++
	}
	if b {
		q.n++
	}
	if c {
		q.n++
	}
	if d {
		q.n++
	}
	if e {
		q.n++
	}
	if g {
		q.n++
	}
	if h {
		q.n++
	}
	if i {
		q.n++
	}
	if j {
		q.n++
	}
	if k {
		q.n++
	}
	if l {
		q.n++
	}
	if m {
		q.n++
	}
	q.mu.Lock() // 1
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1), true, true, true, true, true, true, true, true, true, true, true, true)", "1"}}},
	{name: "relocked in a loop", code: `
func f(q *queue, r *sync.Mutex, c *sync.Cond, v int) {
	q.mu.Lock() // 1
	for range v {
		v++
		//schedtest:assert old(tick) == want()
		q.mu.Unlock()
		q.mu.Lock() // 2
	}
}`, runs: []oldRun{{"q := chain(1); f(q, &q.other, q.cond, 2)", "1 2"}}},
	{name: "held around a loop", code: `
func f(q *queue, r *sync.Mutex, c *sync.Cond, v int) {
	q.mu.Lock() // 1
	for range v {
		v++
		//schedtest:assert old(tick) == want()
	}
}`, runs: []oldRun{{"q := chain(1); f(q, &q.other, q.cond, 2)", "1 1"}}},
	{name: "released in a loop", code: `
func f(q *queue, r *sync.Mutex, c *sync.Cond, v int) {
	for range v {
		q.mu.Lock() // 1
		v++
		q.mu.Unlock()
		//schedtest:assert old(tick) == want()
	}
}`, runs: []oldRun{{"q := chain(1); f(q, &q.other, q.cond, 2)", "0 0"}}},
	{name: "relocked before continue", code: `
func f(q *queue, r *sync.Mutex, c *sync.Cond, v int) {
	q.mu.Lock() // 1
	for range v {
		if v > 1 {
			v = 0
			q.mu.Unlock()
			q.mu.Lock() // 2
			continue
		}
		v++
		//schedtest:assert old(tick) == want()
	}
}`, runs: []oldRun{{"q := chain(1); f(q, &q.other, q.cond, 1)", "1"}, {"q := chain(1); f(q, &q.other, q.cond, 2)", "2"}}},
	{name: "released before break", code: `
func f(q *queue, r *sync.Mutex, c *sync.Cond, v int) {
	q.mu.Lock() // 1
	for range v {
		if v > 1 {
			q.mu.Unlock()
			break
		}
		v++
		//schedtest:assert old(tick) == want()
	}
}`, runs: []oldRun{{"q := chain(1); f(q, &q.other, q.cond, 1)", "1"}}},
	{name: "relocked before goto", code: `
func f(q *queue, r *sync.Mutex, c *sync.Cond, v int) {
	q.mu.Lock() // 1
L:
	v++
	//schedtest:assert old(tick) == want()
	q.mu.Unlock()
	q.mu.Lock() // 2
	if v < 9 {
		goto L
	}
}`, runs: []oldRun{{"q := chain(1); f(q, &q.other, q.cond, 7)", "1 2"}}},
	{name: "try lock in a condition", code: `
func f(q *queue, r *sync.Mutex, c *sync.Cond, v int) {
	if q.mu.TryLock() { // 1
		v++
		//schedtest:assert old(tick) == want()
	}
}`, runs: []oldRun{{"q := chain(1); f(q, &q.other, q.cond, 1)", "1"}}},
	{name: "try lock in a case", code: `
func f(q *queue, r *sync.Mutex, c *sync.Cond, v int) {
	switch { // 1
	case q.mu.TryLock():
		v++
		//schedtest:assert old(tick) == want()
	}
}`, runs: []oldRun{{"q := chain(1); f(q, &q.other, q.cond, 1)", "1"}}},
	{name: "released before return", code: `
func f(q *queue, r *sync.Mutex, c *sync.Cond, v int) {
	q.mu.Lock() // 1
	if v > 1 {
		q.mu.Unlock()
		return
	}
	v++
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"q := chain(1); f(q, &q.other, q.cond, 1)", "1"}}},
	{name: "released before panic", code: `
func f(q *queue, r *sync.Mutex, c *sync.Cond, v int) {
	q.mu.Lock() // 1
	if v > 1 {
		q.mu.Unlock()
		panic(v)
	}
	v++
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"q := chain(1); f(q, &q.other, q.cond, 1)", "1"}}},
	{name: "released before the end of a loop", code: `
func f(q *queue, r *sync.Mutex, c *sync.Cond, v int) {
	q.mu.Lock() // 1
	for {
		if v > 1 {
			q.mu.Unlock()
			break
		}
	}
	v++
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"q := chain(1); f(q, &q.other, q.cond, 2)", "0"}}},
	{name: "released by a literal that returns", code: `
func f(q *queue, r *sync.Mutex, c *sync.Cond, v int) {
	q.mu.Lock() // 1
	func() {
		q.mu.Unlock()
		return
	}()
	v++
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"q := chain(1); f(q, &q.other, q.cond, 1)", "0"}}},
	{name: "no wait", code: `
func f(q *queue, r *sync.Mutex, c *sync.Cond, v int) {
	q.mu.Lock() // 1
	for v > 1 {
		c.Wait() // 2
	}
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"q := chain(1); f(q, &q.other, q.cond, 1)", "1"}}},
	{name: "wait or not", code: `
func f(q *queue, r *sync.Mutex, c *sync.Cond, v int) {
	q.mu.Lock() // 1
	for v > 1 {
		v--
		c.Wait() // 2
	}
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"q := chain(1); f(q, &q.other, q.cond, 1)", "1"}, {"q := chain(1); go wake(q); f(q, &q.other, q.cond, 2)", "2"}}},
	{name: "released after a wait", code: `
func f(q *queue, r *sync.Mutex, c *sync.Cond, v int) {
	q.mu.Lock() // 1
	c.Wait()    // 2
	q.mu.Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"q := chain(1); go wake(q); f(q, &q.other, q.cond, 0)", "0"}, {"q, r := chain(1), held(); go wake(r); f(q, nil, r.cond, 0)", "2"}}},
	{name: "wait with a lock of the caller", code: `
func f(q *queue, r *sync.Mutex, c *sync.Cond, v int) {
	c.Wait() // 1
	q.mu.Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"q := held(); go wake(q); f(q, &q.other, q.cond, 0)", "0"}, {"q, r := held(), held(); go wake(r); f(q, nil, r.cond, 0)", "1"}}},
	{name: "wait with two locks", code: `
func f(q *queue, r *sync.Mutex, c *sync.Cond, v int) {
	q.mu.Lock() // 1
	r.Lock()    // 2
	c.Wait()    // 3
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"q := chain(1); go wake(q); f(q, &q.other, q.cond, 0)", "3"}}},
	{name: "second lock released after a wait", code: `
func f(q *queue, r *sync.Mutex, c *sync.Cond, v int) {
	q.mu.Lock() // 1
	r.Lock()    // 2
	c.Wait()    // 3
	r.Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"q := chain(1); go wake(q); f(q, &q.other, q.cond, 0)", "3"}, {"q, r := chain(1), chain(1); go wake(r); f(q, &r.mu, r.cond, 0)", "1"}}},
	{name: "relocked before fallthrough", code: `
func f(q *queue, r *sync.Mutex, c *sync.Cond, v int) {
	q.mu.Lock() // 1
	switch v {
	case 1:
		q.mu.Unlock()
		q.mu.Lock() // 2
		fallthrough
	case 2:
		v++
		//schedtest:assert old(tick) == want()
	}
}`, runs: []oldRun{{"q := chain(1); f(q, &q.other, q.cond, 1)", "2"}, {"q := chain(1); f(q, &q.other, q.cond, 2)", "1"}}},
	{name: "locked before fallthrough", code: `
func f(q *queue, r *sync.Mutex, c *sync.Cond, v int) {
	switch v {
	case 1:
		q.mu.Lock() // 1
		fallthrough
	case 2:
		v++
		//schedtest:assert old(tick) == want()
	}
}`, runs: []oldRun{{"q := chain(1); f(q, &q.other, q.cond, 1)", "1"}, {"q := chain(1); f(q, &q.other, q.cond, 2)", "0"}}},
	{name: "relocked before an outer continue", code: `
func f(q *queue, r *sync.Mutex, c *sync.Cond, v int) {
	q.mu.Lock() // 1
L:
	for range 3 {
		for range v {
			if v > 1 {
				v = 1
				q.mu.Unlock()
				q.mu.Lock() // 2
				continue L
			}
			v++
			//schedtest:assert old(tick) == want()
		}
	}
}`, runs: []oldRun{{"q := chain(1); f(q, &q.other, q.cond, 1)", "1 2"}}},
	{name: "try lock that fails", code: `
func f(q *queue, r *sync.Mutex, c *sync.Cond, v int) {
	q.mu.Lock() // 1
	select {
	default:
		if q.mu.TryLock() { // 2
			break
		}
	}
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"q := chain(1); f(q, &q.other, q.cond, 1)", "1"}}},
	{name: "goto past a lock", code: `
func f(q *queue, r *sync.Mutex, c *sync.Cond, v int) {
	if v > 1 {
		goto L
	}
	q.mu.Lock() // 1
L:
	v++
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"q := chain(1); f(q, &q.other, q.cond, 1)", "1"}, {"q := chain(1); f(q, &q.other, q.cond, 2)", "0"}}},
	{name: "goto past the assert", code: `
func f(q *queue, r *sync.Mutex, c *sync.Cond, v int) {
	if v > 1 {
		goto L
	}
	q.mu.Lock() // 1
	v++
	//schedtest:assert old(tick) == want()
	q.mu.Unlock()
L:
	v++
}`, runs: []oldRun{{"q := chain(1); f(q, &q.other, q.cond, 1)", "1"}}},
	{name: "goto past a block", code: `
func f(q *queue, r *sync.Mutex, c *sync.Cond, v int) {
	if v > 1 {
		goto L
	}
	if v < 1 {
		q.mu.Lock() // 1
		v++
		//schedtest:assert old(tick) == want()
		q.mu.Unlock()
	}
L:
	v++
}`, runs: []oldRun{{"q := chain(1); f(q, &q.other, q.cond, 0)", "1"}}},
	{name: "lock in a block", code: `
func f(q *queue, r *sync.Mutex, c *sync.Cond, v int) {
	{
		q.mu.Lock() // 1
	}
	v++
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"q := chain(1); f(q, &q.other, q.cond, 0)", "1"}}},
	{name: "lock before a condition", code: `
func f(q *queue, r *sync.Mutex, c *sync.Cond, v int) {
	if q.mu.Lock(); v > 1 { // 1
		v++
		//schedtest:assert old(tick) == want()
	}
}`, runs: []oldRun{{"q := chain(1); f(q, &q.other, q.cond, 2)", "1"}}},
	{name: "released by a method value after a lock", code: `
func f(q *queue, r *sync.Mutex, c *sync.Cond, v int) {
	q.mu.Lock() // 1
	unlock := q.mu.Unlock
	unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"q := chain(1); f(q, &q.other, q.cond, 2)", "0"}}},
	{name: "lock in an else branch", code: `
func f(q *queue, r *sync.Mutex, c *sync.Cond, v int) {
	if v > 1 { // 1
	} else if q.mu.Lock(); v > 0 {
		//schedtest:assert old(tick) == want()
	}
}`, runs: []oldRun{{"q := chain(1); f(q, &q.other, q.cond, 1)", "1"}}},
	{name: "lock before a loop", code: `
func f(q *queue, r *sync.Mutex, c *sync.Cond, v int) {
	for q.mu.Lock(); v < 3; v++ { // 1
		//schedtest:assert old(tick) == want()
	}
}`, runs: []oldRun{{"q := chain(1); f(q, &q.other, q.cond, 1)", "1 1"}}},
	{name: "lock before a loop without a condition", code: `
func f(q *queue, r *sync.Mutex, c *sync.Cond, v int) {
	for q.mu.Lock(); ; { // 1
		//schedtest:assert old(tick) == want()
		if v++; v > 2 {
			break
		}
	}
}`, runs: []oldRun{{"q := chain(1); f(q, &q.other, q.cond, 1)", "1 1"}}},
	{name: "lock after each iteration", code: `
func f(q *queue, r *sync.Mutex, c *sync.Cond, v int) {
	for ; v < 3; q.mu.Lock() { // 1
		v++
		//schedtest:assert old(tick) == want()
		if v > 1 {
			q.mu.Unlock()
		}
		tick = 5
	}
}`, runs: []oldRun{{"q := chain(1); f(q, &q.other, q.cond, 0)", "0 5 5"}}},
	{name: "lock after each iteration without a condition", code: `
func f(q *queue, r *sync.Mutex, c *sync.Cond, v int) {
	for ; ; q.mu.Lock() { // 1
		v++
		//schedtest:assert old(tick) == want()
		if v > 2 {
			break
		}
		if v > 1 {
			q.mu.Unlock()
		}
		tick = 5
	}
}`, runs: []oldRun{{"q := chain(1); f(q, &q.other, q.cond, 0)", "0 5 5"}}},
	{name: "lock before a switch", code: `
func f(q *queue, r *sync.Mutex, c *sync.Cond, v int) {
	switch q.mu.Lock(); v { // 1
	case 1:
		//schedtest:assert old(tick) == want()
	}
}`, runs: []oldRun{{"q := chain(1); f(q, &q.other, q.cond, 1)", "1"}}},
	{name: "lock before a switch without a tag", code: `
func f(q *queue, r *sync.Mutex, c *sync.Cond, v int) {
	switch q.mu.Lock(); { // 1
	case v == 1:
		//schedtest:assert old(tick) == want()
	}
}`, runs: []oldRun{{"q := chain(1); f(q, &q.other, q.cond, 1)", "1"}}},
	{name: "lock before a type switch", code: `
func f(q *queue, r *sync.Mutex, c *sync.Cond, v int) {
	switch q.mu.Lock(); x := any(v).(type) { // 1
	case int:
		_ = x
		//schedtest:assert old(tick) == want()
	}
}`, runs: []oldRun{{"q := chain(1); f(q, &q.other, q.cond, 1)", "1"}}},
	{name: "taken by a method value", code: `
func f(q *queue, r *sync.Mutex, c *sync.Cond, v int) {
	lock := q.mu.Lock
	lock() // 1
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"q := chain(1); f(q, &q.other, q.cond, 1)", "1"}}},
	{name: "taken by a method value of a caller", code: `
func f(q *queue, r *sync.Mutex, c *sync.Cond, v int) {
	func(lock func()) {
		lock() // 1
		//schedtest:assert old(tick) == want()
	}(q.mu.Lock)
}`, runs: []oldRun{{"q := chain(1); f(q, &q.other, q.cond, 1)", "1"}}},
	{name: "taken by a method value that tries", code: `
func f(q *queue, r *sync.Mutex, c *sync.Cond, v int) {
	try := q.mu.TryLock
	if try() { // 1
		//schedtest:assert old(tick) == want()
	}
}`, runs: []oldRun{{"q := chain(1); f(q, &q.other, q.cond, 1)", "1"}}},
	{name: "taken by a method expression", code: `
func f(q *queue, r *sync.Mutex, c *sync.Cond, v int) {
	lock := (*sync.Mutex).Lock
	lock(&q.mu) // 1
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"q := chain(1); f(q, &q.other, q.cond, 1)", "1"}}},
	{name: "taken by a function value or not", code: `
func f(q *queue, r *sync.Mutex, c *sync.Cond, v int) {
	lock := q.mu.Lock
	if v > 1 {
		lock = func() { q.mu.Lock() }
	}
	lock() // 1
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"q := chain(1); f(q, &q.other, q.cond, 1)", "1"}, {"q := chain(1); f(q, &q.other, q.cond, 2)", "0"}}},
	{name: "taken by the lock of a caller", code: `
func f(q *queue, r *sync.Mutex, c *sync.Cond, v int) {
	r.Lock() // 1
	func() {
		q.mu.Lock() // 2
		//schedtest:assert old(tick) == want()
	}()
}`, runs: []oldRun{{"q := chain(1); f(q, &q.other, q.cond, 1)", "2"}}},
	{name: "try lock without its result", code: `
func f(q *queue, r *sync.Mutex, c *sync.Cond, v int) {
	q.mu.TryLock() // 1
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"q := chain(1); f(q, &q.other, q.cond, 1)", "1"}, {"q := held(); f(q, &q.other, q.cond, 1)", "0"}}},
	{name: "try lock in an assignment", code: `
func f(q *queue, r *sync.Mutex, c *sync.Cond, v int) {
	ok := v > 0 && q.mu.TryLock() // 1
	_ = ok
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"q := chain(1); f(q, &q.other, q.cond, 1)", "1"}, {"q := chain(1); f(q, &q.other, q.cond, 0)", "0"}}},
	{name: "released by a function", code: `
func f(q *queue, r *sync.Mutex, c *sync.Cond, v int) {
	q.mu.Lock() // 1
	release(&q.mu)
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"q := chain(1); f(q, &q.other, q.cond, 1)", "0"}}},
	{name: "replaced by a function", code: `
func f(q *queue, r *sync.Mutex, c *sync.Cond, v int) {
	q.mu.Lock() // 1
	release(&q.mu)
	take(&q.mu)
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"q := chain(1); f(q, &q.other, q.cond, 1)", "0"}}},
	{name: "second lock released by a function", code: `
func f(q *queue, r *sync.Mutex, c *sync.Cond, v int) {
	q.mu.Lock() // 1
	r.Lock()    // 2
	release(r)
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"q := chain(1); f(q, &q.other, q.cond, 1)", "1"}}},
	{name: "released by another actor", code: `
func f(q *queue, r *sync.Mutex, c *sync.Cond, v int) {
	q.mu.Lock() // 1
	done := make(chan int)
	go func() {
		q.mu.Unlock()
		done <- 1
	}()
	<-done
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"q := chain(1); f(q, &q.other, q.cond, 1)", "0"}}},
	{name: "taken over by another actor", part: 1, code: `
func f(q *queue, r *sync.Mutex, c *sync.Cond, v int) {
	q.mu.Lock() // 1
	r.Lock()    // 2
	done := make(chan int)
	go func() {
		r.Unlock()
		r.Lock() // 3
		done <- 1
	}()
	<-done
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"q := chain(1); f(q, &q.other, q.cond, 1)", "1"}}},
	{name: "old panics at a lock that is released", code: `
func f(q *queue, r *sync.Mutex, c *sync.Cond, v int) {
	q.next = q
	p := (*queue)(nil)
	if q.mu.Lock(); v > 0 {
		q.next = p
	}
	r.Lock()
	q.mu.Unlock()
	q.next = q
	r.Unlock()
	r.Lock()
	//schedtest:assert old(q.next.n) == 1
}`, runs: []oldRun{{"q := chain(1); f(q, &q.other, q.cond, 1)", ""}}},
	{name: "old panics at the start", code: `
func f(q *queue, r *sync.Mutex, c *sync.Cond, v int) {
	q.next = q
	q.mu.Lock()
	//schedtest:assert old(q.next.n) == 1
}`, runs: []oldRun{{"q := chain(1); f(q, &q.other, q.cond, 1)", ""}}},
	{name: "a lock of the program", code: `
type guard struct {
	mu sync.Mutex
	n  int
}

func (g *guard) Lock() {
	g.mu.Lock()
	g.n++
}
func (g *guard) Unlock() { g.mu.Unlock() }
func f(g *guard, l sync.Locker) {
	g.Lock() // 1
	//schedtest:assert old(tick) == want()
	g.Unlock()
	//schedtest:assert old(tick) == want()
	l.Lock() // 2
	//schedtest:assert old(tick) == want()
	lock := g.Lock
	l.Unlock()
	lock() // 3
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"g := new(guard); f(g, g)", "1 0 2 3"}, {"f(new(guard), new(sync.Mutex))", "1 0 2 3"}, {"f(new(guard), new(sync.RWMutex))", "1 0 2 3"}, {"f(new(guard), new(sync.RWMutex).RLocker())", "1 0 2 3"}}},
	{name: "a lock of the program that tries", code: `
type trial struct{ mu sync.RWMutex }

func (g *trial) RLock()         { g.mu.RLock() }
func (g *trial) RUnlock()       { g.mu.RUnlock() }
func (g *trial) TryRLock() bool { return g.mu.TryRLock() }
func f(g *trial) {
	if g.TryRLock() { // 1
		//schedtest:assert old(tick) == want()
	}
	if g.TryRLock() { // 2
		//schedtest:assert old(tick) == want()
	}
	g.RUnlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(new(trial))", "1 2 1"}}},
	{name: "promoted lock", part: 1, code: `
type wrap struct{ *sync.Mutex }

func f(w wrap) {
	w.Lock() // 1
	//schedtest:assert old(tick) == want()
	w.Unlock()
	lock := w.Lock
	lock() // 2
	//schedtest:assert old(tick) == want()
	w.Mutex.Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(wrap{new(sync.Mutex)})", "1 2 0"}}},
	{name: "lock through a type parameter", code: `
func f[T sync.Locker](l T) {
	l.Lock() // 1
	//schedtest:assert old(tick) == want()
	l.Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(new(sync.Mutex))", "1 0"}, {"f[sync.Locker](new(sync.RWMutex))", "1 0"}}},
	{name: "changed through a converted pointer", code: `
type box struct{ cur *queue }
type bag box

func f(x *box, q *queue) {
	x.cur.mu.Lock() // 1
	(*bag)(x).cur = q
	x.cur.mu.Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(&box{chain(1)}, held())", "1"}, {"q := chain(1); f(&box{q}, q)", "0"}}},
	{name: "changed through an alias", code: `
func f(l, m *list) {
	l.cur.mu.Lock() // 1
	m.advance()
	l.cur.mu.Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"l := links(1); f(l, l)", "1"}, {"f(links(1), links(1))", "0"}}},
	{name: "recursion", code: `
func f(q *queue, n int) {
	//schedtest:assert old(tick) == want()
	q.mu.Lock() // 1
	if n > 0 {
		f(q.next, n-1)
	}
	tick = 7
	q.other.Lock() // 2
	q.other.Unlock()
	//schedtest:assert old(tick) == want()
	q.mu.Unlock()
}`, runs: []oldRun{{"f(chain(2), 1)", "0 1 1 1"}}},
	{name: "lock of a returned call", code: `
func lockIt(q *queue) { q.mu.Lock() }
func both(q *queue) {
	q.mu.Lock()
	q.other.Lock()
}
func f(q *queue) {
	lockIt(q) // 1
	//schedtest:assert old(tick) == want()
	q.mu.Unlock()
	both(q) // 2
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1))", "0 0"}}},
	{name: "locks after a recovered panic", code: `
func fail(q *queue) {
	defer func() { _ = recover() }()
	q.mu.Lock()
	panic(1)
}
func f(q *queue) {
	q.other.Lock() // 1
	fail(q)        // 2
	//schedtest:assert old(tick) == want()
	q.other.Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1))", "1 0"}}},
	{name: "assert in a deferred call", code: `
func f(q *queue) {
	q.mu.Lock() // 1
	defer func() {
		//schedtest:assert old(tick) == want()
		q.other.Lock() // 2
		//schedtest:assert old(tick) == want()
	}()
	tick = 5
}`, runs: []oldRun{{"f(chain(1))", "5 2"}}},
	{name: "several olds", code: `
func f(q *queue, r *sync.Mutex) {
	q.n = 1
	q.mu.Lock()
	q.n = 2
	m := 5
	r.Lock()
	q.n = 3
	m = 6
	_ = m
	//schedtest:assert old(q.n) == 2 && old(m) == 5 && old(q.n+m) == 7
	r.Unlock()
	//schedtest:assert old(q.n) == 1
}`, runs: []oldRun{{"q := chain(1); q.n = 0; f(q, &q.other)", ""}}},
	{name: "old in a called contract", code: `
func check(q *queue) bool {
	q.other.TryLock()
	//schedtest:assert old(q.n) == 99
	return true
}
func f(q *queue) {
	q.mu.Lock()
	q.n++
	//schedtest:assert old(q.n) == q.n-1
}`, runs: []oldRun{{"f(chain(1))", ""}}},
	{name: "old calls a method that locks", code: `
func (q *queue) size() int {
	q.other.Lock()
	defer q.other.Unlock()
	return q.n
}
func f(q *queue) {
	q.n++
	q.mu.Lock()
	q.n++
	//schedtest:assert old(q.size()) == 2 && old(q.size()+1) == 3
	q.mu.Unlock()
	//schedtest:assert old(q.size()) == 1
}`, runs: []oldRun{{"f(chain(1))", ""}}},
	{name: "old recovers a panic", code: `
func (q *queue) safe() (n int) {
	defer func() {
		if recover() != nil {
			n = 3
		}
	}()
	return q.next.n
}
func (q *queue) unsafe() int {
	if q.next == nil {
		panic("none")
	}
	return q.next.n
}
func f(q *queue) {
	q.mu.Lock()
	q.next = q
	q.other.Lock()
	//schedtest:assert old(q.unsafe()) == 1
	q.next = nil
	q.other.Unlock()
	//schedtest:assert old(q.safe()) == 3
}`, runs: []oldRun{{"f(chain(1))", ""}}},
	{name: "named bool", code: `
type flag bool

func f(q *queue, on flag) {
	if q.mu.Lock(); on { // 1
		//schedtest:assert old(tick) == want()
	}
	for q.other.Lock(); on; { // 2
		//schedtest:assert old(tick) == want()
		on = false
	}
}`, runs: []oldRun{{"f(chain(1), true)", "1 2"}}},
	{name: "released in a loop by a saved pointer", code: `
func f(q *queue) {
	var last *queue
	for range 2 {
		if last != nil {
			last.mu.Unlock()
		}
		q.mu.Lock() // 1
		last = q
		//schedtest:assert old(tick) == want()
		q = q.next
	}
}`, runs: []oldRun{{"f(chain(2))", "1 1"}}},
	{name: "captured variable that changes", code: `
func f(q, r *queue) {
	set := func() { q = r }
	q.mu.Lock() // 1
	set()
	q.mu.Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1), held())", "1"}, {"q := chain(1); f(q, q)", "0"}}},
	{name: "variable of each iteration", code: `
func f(all []*queue) {
	var unlock func()
	for _, q := range all {
		q.mu.Lock() // 1
		if unlock == nil {
			unlock = func() { q.mu.Unlock() }
		} else {
			unlock()
		}
	}
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f([]*queue{chain(1), chain(1)})", "1"}, {"f([]*queue{chain(1), chain(1), held()}[:1])", "1"}}},
	{name: "lock on one side of a try", code: `
func f(q *queue) {
	if q.mu.TryLock() { // 1
		q.n++
	}
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1))", "1"}, {"f(held())", "0"}}},
	{name: "wait in a called function", code: `
func sleep(q *queue) { q.cond.Wait() }
func f(q *queue) {
	q.mu.Lock() // 1
	sleep(q)
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"q := chain(1); go wake(q); f(q)", "0"}}},
	{name: "unlock of another element in a loop", code: `
func f(all []*queue) {
	for i, q := range all {
		if i > 0 {
			q.mu.Unlock()
			//schedtest:assert old(tick) == want()
			return
		}
		q.mu.Lock() // 1
	}
}`, runs: []oldRun{{"f([]*queue{chain(1), held()})", "1"}}},
	{name: "unlock of a captured variable in a loop", code: `
func f(all []*queue) {
	var r *queue
	look := func() int { return r.n }
	for i := 0; ; i++ {
		r = all[i]
		if i > 0 {
			r.mu.Unlock()
			break
		}
		r.mu.Lock() // 1
		_ = look()
	}
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f([]*queue{chain(1), held()})", "1"}}},
	{name: "released by a deferred call", code: `
func drop(q *queue) { defer q.mu.Unlock() }
func f(q *queue) {
	q.mu.Lock() // 1
	drop(q)
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1))", "0"}}},
	{name: "released by a go statement", code: `
func f(q *queue) {
	q.mu.Lock() // 1
	done := make(chan int)
	go q.mu.Unlock()
	go func() { done <- 1 }()
	<-done
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1))", "0"}}},
	{name: "read lock released twice", code: `
func twice(q *queue) {
	q.rw.RLock()
	defer q.rw.RUnlock()
	q.rw.RUnlock()
}
func f(q *queue) {
	q.rw.RLock() // 1
	twice(q)
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1))", "0"}}},
	{name: "read lock with two unlocks", code: `
func f(q *queue) {
	q.rw.RLock() // 1
	q.rw.RLock() // 2
	q.rw.RUnlock()
	//schedtest:assert old(tick) == want()
	q.rw.RUnlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1))", "1 0"}}},
	{name: "locked on one path", code: `
func f(q *queue, c bool) {
	if c {
		q.mu.Lock() // 1
	}
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1), true)", "1"}, {"f(chain(1), false)", "0"}}},
	{name: "one of two queues", code: `
func f(q, r *queue, c bool) {
	if c {
		q.mu.Lock() // 1
	} else {
		r.mu.Lock() // 2
	}
	//schedtest:assert old(tick) == want()
	if c {
		q = r
		q.mu.Unlock()
	}
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1), held(), true)", "1 1"}, {"f(chain(1), chain(1), false)", "2 2"}, {"q := chain(1); f(q, q, true)", "1 0"}}},
	{name: "released by a walk", code: `
func walk(q *queue) {
	q.mu.Lock()
	for q.next != nil {
		q = q.next
	}
	q.mu.Unlock()
}
func f(q, r *queue) {
	r.mu.Lock() // 1
	walk(q)
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"q := chain(2); f(q, q.next)", "0"}, {"f(chain(1), chain(1))", "1"}}},
	{name: "late unlock", code: `
type lazy struct{ mu sync.Mutex }

func (l *lazy) Lock()   { l.mu.Lock() }
func (l *lazy) Unlock() {}
func f(l sync.Locker) {
	l.Lock() // 1
	l.Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(new(lazy))", "1"}}},
	{name: "lock through a fixed field", code: `
type part struct{ q *queue }

func f(p *part) {
	p.q.mu.Lock() // 1
	//schedtest:assert old(tick) == want()
	p.q.mu.Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(&part{q: chain(1)})", "1 0"}}},
	{name: "field that another function sets", code: `
type part struct{ q *queue }

func set(p *part, q *queue) { p.q = q }
func f(p *part, q *queue) {
	p.q.mu.Lock() // 1
	set(p, q)
	p.q.mu.Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(&part{q: chain(1)}, held())", "1"}, {"q := chain(1); f(&part{q: q}, q)", "0"}}},
	{name: "field set after another function can see it", code: `
type part struct{ q *queue }

func f(q, r *queue) {
	p := &part{q: q}
	first := func(p *part) { p.q.mu.Lock(); p.q.other.Lock() }
	first(p)
	p.q = r
	p.q.mu.Unlock()
	p.q.mu.Lock() // 1
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1), held())", "1"}}},
	{name: "field set in the block that creates it", code: `
type part struct{ q *queue }

func f(q, r *queue) {
	p := &part{q: q}
	p.q.mu.Lock() // 1
	p.q = r
	p.q.mu.Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1), held())", "1"}}},
	{name: "struct replaced by a copy", code: `
type part struct{ q *queue }

func f(p, o *part) {
	p.q.mu.Lock() // 1
	*p = *o
	p.q.mu.Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(&part{q: chain(1)}, &part{q: held()})", "1"}}},
	{name: "element replaced", code: `
type part struct{ q *queue }

func f(all, more []part) {
	p := &all[0]
	p.q.mu.Lock() // 1
	copy(all, more)
	p.q.mu.Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f([]part{{chain(1)}}, []part{{held()}})", "1"}}},
	{name: "element replaced by append", code: `
type part struct{ q *queue }

func f(all []part, q *queue) {
	p := &all[0]
	p.q.mu.Lock() // 1
	_ = append(all[:0], part{q})
	p.q.mu.Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f([]part{{chain(1)}}, held())", "1"}}},
	{name: "field with an address elsewhere", code: `
type part struct{ q *queue }

func f(p *part, r *queue) {
	at := &p.q
	p.q.mu.Lock() // 1
	*at = r
	p.q.mu.Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(&part{q: chain(1)}, held())", "1"}}},
	{name: "fixed field of a nested struct", code: `
type part struct{ in struct{ q *queue } }

func f(p *part, r *queue) {
	p.in.q.mu.Lock() // 1
	p.in = struct{ q *queue }{r}
	p.in.q.mu.Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"p := new(part); p.in.q = chain(1); f(p, held())", "1"}}},
	{name: "package variable that changes", code: `
var shared *queue

func f(r *queue) {
	shared.mu.Lock() // 1
	shared = r
	shared.mu.Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"shared = chain(1); f(held())", "1"}}},
	{name: "released by a deferred literal", code: `
func add(q *queue) {
	q.mu.Lock()
	defer func() { q.mu.Unlock() }()
	q.n++
}
func f(q *queue) {
	add(q)
	q.mu.Lock() // 1
	defer func() {
		//schedtest:assert old(tick) == want()
		q.mu.Unlock()
		//schedtest:assert old(tick) == want()
	}()
	//schedtest:assert old(tick) == want()
	tick = 7
}`, runs: []oldRun{{"f(chain(1))", "1 7 7"}}},
	{name: "released by a method after the assert", code: `
func (q *queue) unlock() { q.mu.Unlock() }
func f(q *queue) {
	q.mu.Lock() // 1
	//schedtest:assert old(tick) == want()
	q.unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1))", "1 0"}}},
	{name: "deferred method releases", code: `
func (q *queue) unlock() { q.mu.Unlock() }
func f(q *queue) {
	q.mu.Lock() // 1
	defer q.unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1))", "1"}}},
	{name: "released by a method of a called function", code: `
func (q *queue) unlock() { q.mu.Unlock() }
func other(q *queue)     { q.unlock() }
func f(q *queue) {
	q.mu.Lock() // 1
	other(q)
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1))", "0"}}},
	{name: "released by a method of a function without a lock", code: `
func (q *queue) unlock() { q.mu.Unlock() }
func other(q, r *queue)  { r.unlock() }
func f(q, r *queue) {
	q.mu.Lock() // 1
	other(r, q)
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1), chain(1))", "0"}}},
	{name: "released by a function value", code: `
func (q *queue) unlock() { q.mu.Unlock() }
func f(q *queue) {
	unlock := (*queue).unlock
	q.mu.Lock() // 1
	run := func(g func(*queue)) { g(q) }
	run(unlock)
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1))", "0"}}},
	{name: "released by a function in a variable", code: `
func free(q *queue) { q.mu.Unlock() }
func f(q *queue) {
	run := func(g func(*queue)) { g(q) }
	q.mu.Lock() // 1
	run(free)
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1))", "0"}}},
	{name: "released by a method value of a function", code: `
func (q *queue) unlock() { q.mu.Unlock() }
func f(q *queue) {
	q.mu.Lock() // 1
	use(q.unlock)
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1))", "0"}}},
	{name: "released by a method of an interface", code: `
func (q *queue) unlock() { q.mu.Unlock() }

type freer interface{ unlock() }

func free(x freer) { x.unlock() }
func f(q *queue) {
	q.mu.Lock() // 1
	free(q)
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1))", "0"}}},
	{name: "released by a function on another goroutine", code: `
func free(q *queue, done chan int) {
	q.mu.Unlock()
	done <- 1
}
func f(q *queue) {
	done := make(chan int)
	q.mu.Lock() // 1
	go free(q, done)
	<-done
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1))", "0"}}},
	{name: "released by a stored literal", code: `
func f(q *queue) {
	free := func() { q.mu.Unlock() }
	q.mu.Lock() // 1
	use(free)
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1))", "0"}}},
	{name: "read lock of a function that releases another", code: `
func g(q *queue) {
	q.rw.RLock() // 2
	//schedtest:assert old(tick) == want()
	q.rw.RUnlock()
	//schedtest:assert old(tick) == want()
	q.rw.RUnlock()
}
func f(q *queue) {
	q.rw.RLock()
	tick = 7
	g(q)
}`, runs: []oldRun{{"f(chain(1))", "2 7"}}},
	{name: "function that releases twice", code: `
func twice(q *queue) {
	q.rw.RUnlock()
	q.rw.RUnlock()
}
func g(q *queue) {
	q.rw.RLock()
	twice(q)
}
func f(q *queue) {
	q.rw.RLock() // 1
	g(q)
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1))", "0"}}},
	{name: "function that releases under a condition", code: `
func free(q *queue, c bool) {
	if c {
		q.mu.Unlock()
	}
}
func f(q *queue, c bool) {
	q.mu.Lock() // 1
	free(q, c)
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1), true)", "0"}, {"f(chain(1), false)", "1"}}},
	{name: "function that releases another argument", code: `
func free(q, r *queue) { r.mu.Unlock() }
func g(q, r *queue) {
	r.mu.Lock()
	free(r, q)
	r.mu.Unlock()
}
func f(q *queue) {
	q.mu.Lock() // 1
	g(q, chain(1))
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1))", "0"}}},
	{name: "literal that releases a captured mutex", code: `
func f() {
	var mu sync.Mutex
	free := func() { mu.Unlock() }
	mu.Lock() // 1
	//schedtest:assert old(tick) == want()
	free()
	//schedtest:assert old(tick) == want()
	mu.Lock() // 2
	defer free()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f()", "1 0 2"}}},
	{name: "wait through an interface", code: `
func (q *queue) sleep() { q.cond.Wait() }

type sleeper interface{ sleep() }

func other(x sleeper) { x.sleep() }
func f(q *queue) {
	q.mu.Lock() // 1
	other(q)
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"q := chain(1); go wake(q); f(q)", "0"}}},
	{name: "wait in a method value", part: 2, code: `
func (q *queue) sleep() { q.cond.Wait() }
func f(q *queue) {
	q.mu.Lock() // 1
	use(q.sleep)
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"q := chain(1); go wake(q); f(q)", "0"}}},
	{name: "wait in a method expression", code: `
func (q *queue) sleep()              { q.cond.Wait() }
func other(g func(*queue), q *queue) { g(q) }
func f(q *queue) {
	q.mu.Lock() // 1
	other((*queue).sleep, q)
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"q := chain(1); go wake(q); f(q)", "0"}}},
	{name: "wait in a literal of a named type", part: 2, code: `
type action func()

func other(g action) { g() }
func f(q *queue) {
	q.mu.Lock() // 1
	other(func() { q.cond.Wait() })
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"q := chain(1); go wake(q); f(q)", "0"}}},
	{name: "wait in a function that Once calls", part: 2, code: `
func f(q *queue) {
	var once sync.Once
	q.mu.Lock() // 1
	once.Do(func() { q.cond.Wait() })
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"q := chain(1); go wake(q); f(q)", "0"}}},
	{name: "wait in a promoted method", code: `
func (q *queue) sleep() { q.cond.Wait() }

type wrapped struct{ *queue }
type sleeper interface{ sleep() }

func other(x sleeper) { x.sleep() }
func f(q *queue) {
	q.mu.Lock() // 1
	other(wrapped{q})
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"q := chain(1); go wake(q); f(q)", "0"}}},
	{name: "read lock released by a method value", code: `
func f(q *queue) {
	q.rw.RLock() // 1
	use(q.rw.RUnlock)
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1))", "0"}}},
	{name: "assert in a deferred literal", code: `
func f(q *queue) {
	q.mu.Lock() // 1
	defer func() {
		//schedtest:assert old(tick) == want()
		q.other.Lock()
		q.other.Unlock()
		q.mu.Unlock()
	}()
	tick = 7
}`, runs: []oldRun{{"f(chain(1))", "7"}}},
	{name: "field of a nested struct that a copy replaces", code: `
type part struct{ q *queue }
type whole struct{ in part }

func f(p, o *whole) {
	p.in.q.mu.Lock() // 1
	*p = *o
	p.in.q.mu.Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(&whole{part{chain(1)}}, &whole{part{held()}})", "1"}}},
	{name: "field that errors.As replaces", code: `
type failed struct{ q *queue }

func (failed) Error() string { return "failed" }
func f(q, r *queue) {
	err := failed{q: q}
	err.q.mu.Lock() // 1
	errors.As(failed{q: r}, &err)
	err.q.mu.Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1), held())", "1"}}},
	{name: "field that a type with a tag sets", code: `
type part struct{ q *queue }
type tagged struct {
	q *queue "tag"
}

func f(p *part, r *queue) {
	p.q.mu.Lock() // 1
	(*tagged)(p).q = r
	p.q.mu.Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(&part{q: chain(1)}, held())", "1"}}},
	{name: "lock that a type with a tag releases", code: `
type lock struct{ mu sync.Mutex }
type tagged struct {
	mu sync.Mutex "tag"
}

func unlock(l *tagged) { l.mu.Unlock() }
func f(l *lock) {
	l.mu.Lock() // 1
	unlock((*tagged)(l))
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(new(lock))", "0"}}},
	{name: "deferred literal in a loop", code: `
func f(q *queue) {
	unlock := func() { q.rw.RUnlock() }
	for range 2 {
		q.rw.RLock() // 1
		defer unlock()
	}
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1))", "1"}}},
	{name: "released twice by a deferred literal", code: `
func twice(q *queue) {
	q.rw.RLock()
	defer func() {
		q.rw.RUnlock()
		q.rw.RUnlock()
	}()
}
func f(q *queue) {
	q.rw.RLock() // 1
	twice(q)
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1))", "0"}}},
	{name: "released by a literal that runs twice", code: `
func twice(q *queue) {
	q.rw.RLock()
	unlock := func() { q.rw.RUnlock() }
	defer unlock()
	unlock()
}
func f(q *queue) {
	q.rw.RLock() // 1
	twice(q)
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1))", "0"}}},
	{name: "released by the call and a deferred literal", code: `
func twice(q *queue) {
	q.rw.RLock()
	defer func() { q.rw.RUnlock() }()
	q.rw.RUnlock()
}
func f(q *queue) {
	q.rw.RLock() // 1
	twice(q)
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1))", "0"}}},
	{name: "moves away from the lock", code: `
func f(q *queue) {
	q.mu.Lock() // 1
	for q.next != nil {
		q = q.next
	}
	q.mu.Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"q := chain(1); q.next = held(); f(q)", "1"}, {"f(chain(1))", "0"}}},
	{name: "lock of a loop and its next", code: `
func f(q *queue) {
	q.mu.Lock() // 1
	for q.next != nil {
		next := q.next
		next.mu.Lock() // 2
		q.mu.Unlock()
		q = next
	}
	//schedtest:assert old(tick) == want()
	q.mu.Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(3))", "2 0"}, {"f(chain(1))", "1 0"}}},
	{name: "part of a lock", code: `
func f(l interface{ Lock() }, q *queue) {
	l.Lock() // 1
	//schedtest:assert old(tick) == want()
	q.mu.Unlock()
	//schedtest:assert old(tick) == want()
	q.mu.Lock() // 2
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"q := chain(1); f(&q.mu, q)", "1 0 2"}}},
	{name: "taken by a library function", code: `
func f(q *queue, once *sync.Once) {
	once.Do(q.mu.Lock) // 1
	//schedtest:assert old(tick) == want()
	q.other.Lock() // 2
	once.Do(q.mu.Lock)
	q.mu.Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1), new(sync.Once))", "0 2"}}},
	{name: "locker without its type", code: `
func f(q *queue) {
	lock := sync.Locker.Lock
	lock(&q.rw) // 1
	//schedtest:assert old(tick) == want()
	q.rw.Unlock()
	lock(q.rw.RLocker()) // 2
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(1))", "1 2"}}},
	{name: "lock around a goexit", code: `
func f(q *queue) {
	done := make(chan int)
	go func() {
		defer close(done)
		q.mu.Lock() // 1
		q.next.mu.Lock()
	}()
	<-done
	//schedtest:assert old(tick) == want()
	q.mu.Unlock()
	//schedtest:assert old(tick) == want()
}`, runs: []oldRun{{"f(chain(2))", "0 0"}}},
}
