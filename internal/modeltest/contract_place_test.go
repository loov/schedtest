package modeltest

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/modeltest/testdata/oldprogram"
)

// lockDecls are the types and helpers of the programs that TestOldRandom
// generates.
const lockDecls = `package oldprogram

import "sync"
import "github.com/loov/schedtest"

// Setup is on the line that it has in the file.
func Setup(s *schedtest.Scenario) {
	s.Go("a", func(a *schedtest.Actor) { randomCase(a.Choose("case", COUNT)); a.Step("done") })
}

type queue struct {
	mu sync.Mutex
	rw sync.RWMutex
	n  int
}
type key struct{ a int }
type list struct {
	cur, after *queue
	locks      []sync.Mutex
}

func (l *list) advance()  { l.cur = l.after }
func (l *list) look() int { return l.cur.n }
func (l *list) skip()     { l.advance() }
func (l *list) shard(k string) *queue { return l.cur }
func reset(l *list)       { *l = list{} }

// tick names the lock statement that ran last.
var tick int

func take(lock func())      { func() { lock() }() }
func release(unlock func()) { unlock() }

// world calls f with the memory that the numbers describe. It holds the locks
// of held itself.
func world(f func(LOCKPARAMS), q, r, cur, after, at, i, n, off int, some, m [2]int, c, d bool, held [4]bool) {
	qs := []*queue{{}, {}}
	l := &list{cur: qs[cur], after: qs[after], locks: make([]sync.Mutex, 2)}
	mus := []*sync.Mutex{&qs[0].mu, &qs[1].mu, &l.locks[0], &l.locks[1]}
	for j, mu := range mus {
		if held[j] {
			mu.Lock()
		}
	}
	tick = 0
	f(qs[q], qs[r], l, []*queue{qs[some[0]], qs[some[1]]}, map[key]*queue{{0}: qs[m[0]], {1}: qs[m[1]]}, mus[at], l.locks[off:], i, n, c, d)
}

`

// lockParams are the parameters of each generated program. Any two of them
// can lead to one mutex.
const lockParams = "q, r *queue, l *list, all []*queue, m map[key]*queue, p *sync.Mutex, locks []sync.Mutex, i, n int, c, d bool"

// lockWorld is the memory of a running program. A pointer to a queue is 0 or
// 1, the number of its mutex, and l.locks holds the mutexes 2 and 3.
type lockWorld struct {
	q, r, cur, after, p, i, n, off int
	all, m                         [2]int
	c, d                           bool

	caller [4]bool // the mutexes that the caller holds
	held   []heldLock
	tick   int  // the lock statement that ran last
	over   bool // the program returned, blocked or panicked
}

// heldLock is a mutex that the function holds and the number of the statement
// that took it, or 0 for a lock that it took in another function.
type heldLock struct{ mutex, line int }

// readLocks is the first number of a read lock, which several can hold.
const readLocks = 4

// lockStep does what a statement of a generated program does.
type lockStep func(w *lockWorld)

// lockNames maps the ways to spell a mutex to the one that they mean.
var lockNames = map[string]func(w *lockWorld) int{
	"q.mu":         func(w *lockWorld) int { return w.q },
	"r.mu":         func(w *lockWorld) int { return w.r },
	"(*q).mu":      func(w *lockWorld) int { return w.q },
	"l.cur.mu":     func(w *lockWorld) int { return w.cur },
	"all[i].mu":    func(w *lockWorld) int { return w.all[w.i] },
	"m[key{0}].mu": func(w *lockWorld) int { return w.m[0] },
	"m[key{1}].mu": func(w *lockWorld) int { return w.m[1] },
	"p":            func(w *lockWorld) int { return w.p },
	"(*p)":         func(w *lockWorld) int { return w.p },
	"locks[0]":     func(w *lockWorld) int { return 2 + w.off },
	"l.locks[0]":   func(w *lockWorld) int { return 2 },
	"l.locks[i]":   func(w *lockWorld) int { return 2 + w.i },
	"q.rw":         func(w *lockWorld) int { return readLocks + w.q },
	"r.rw":         func(w *lockWorld) int { return readLocks + w.r },
}

// lockChanges maps statements that make a name mean another mutex, or look
// like they could, to what they do.
var lockChanges = map[string]func(w *lockWorld){
	"r = q":                func(w *lockWorld) { w.r = w.q },
	"q = r":                func(w *lockWorld) { w.q = w.r },
	"q, r = r, q":          func(w *lockWorld) { w.q, w.r = w.r, w.q },
	"q = l.cur":            func(w *lockWorld) { w.q = w.cur },
	"l.cur = q":            func(w *lockWorld) { w.cur = w.q },
	"l.cur = l.after":      func(w *lockWorld) { w.cur = w.after },
	"l.advance()":          func(w *lockWorld) { w.cur = w.after },
	"_ = l.look()":         func(w *lockWorld) {},
	"all[i] = r":           func(w *lockWorld) { w.all[w.i] = w.r },
	"p = &q.mu":            func(w *lockWorld) { w.p = w.q },
	"p = &l.locks[i]":      func(w *lockWorld) { w.p = 2 + w.i },
	"locks = l.locks":      func(w *lockWorld) { w.off = 0 },
	"locks = l.locks[1:]":  func(w *lockWorld) { w.off = 1 },
	"all[i], i = r, 1 - i": func(w *lockWorld) { w.all[w.i], w.i = w.r, 1-w.i },
	"i = 1 - i":            func(w *lockWorld) { w.i = 1 - w.i },
	"c = !c":               func(w *lockWorld) { w.c = !w.c },
	"*pq = r":              func(w *lockWorld) { w.q = w.r },
}

// lockConds maps the conditions of the if statements to their value.
var lockConds = map[string]func(w *lockWorld) bool{
	"c":          func(w *lockWorld) bool { return w.c },
	"!c":         func(w *lockWorld) bool { return !w.c },
	"d":          func(w *lockWorld) bool { return w.d },
	"q != r":     func(w *lockWorld) bool { return w.q != w.r },
	"r == q":     func(w *lockWorld) bool { return w.q == w.r },
	"l.cur != q": func(w *lockWorld) bool { return w.cur != w.q },
}

// lockThemes are the names, changes and conditions that programs mix. Those of
// one theme often mean one mutex.
var lockThemes = []struct{ names, changes, conds []string }{
	{[]string{"q.mu", "r.mu", "(*q).mu"}, []string{"r = q", "q = r", "q, r = r, q", "*pq = r"}, []string{"q != r", "r == q", "c"}},
	{[]string{"q.rw", "r.rw"}, []string{"r = q", "q = r", "q, r = r, q"}, []string{"q != r", "c"}},
	{[]string{"q.mu", "l.cur.mu"}, []string{"q = l.cur", "l.cur = q", "l.cur = l.after", "l.advance()", "_ = l.look()"}, []string{"l.cur != q", "c"}},
	{[]string{"q.mu", "p", "(*p)", "l.locks[i]"}, []string{"p = &q.mu", "p = &l.locks[i]", "i = 1 - i", "q = r"}, []string{"c", "!c", "d"}},
	{[]string{"locks[0]", "l.locks[0]", "l.locks[i]"}, []string{"locks = l.locks", "locks = l.locks[1:]", "i = 1 - i"}, []string{"c", "!c"}},
	{[]string{"r.mu", "all[i].mu", "m[key{0}].mu", "m[key{1}].mu"}, []string{"all[i] = r", "all[i], i = r, 1 - i", "i = 1 - i", "q, r = r, q"}, []string{"c", "d"}},
}

// lockProgram writes a program and the steps that run it.
type lockProgram struct {
	rand         *rand.Rand
	text         strings.Builder
	line         int
	names, conds []string // the few names and conditions that it uses
	changes      []string
	plain        bool // only call Lock and Unlock directly
}

func (g *lockProgram) emit(format string, args ...any) int {
	fmt.Fprintf(&g.text, format+"\n", args...)
	g.line++
	return g.line
}

// form chooses one of n ways to write a statement. The last ones are plain.
func (g *lockProgram) form(n int) int {
	if g.plain {
		return n
	}
	return g.rand.IntN(n)
}

// lock writes a statement that takes the mutex, one of several ways.
func (g *lockProgram) lock(name string) lockStep {
	try, own := false, true
	read := ""
	if strings.HasSuffix(name, ".rw") {
		read = "R"
	}
	switch g.form(14) {
	default:
		g.emit("tick = %d; %s.%sLock()", g.line+1, name, read)
	case 0:
		try = true
		g.emit("if ok := %s.Try%sLock(); ok { tick = tick }", name, read)
	case 1:
		own = false
		g.emit("take(%s.%sLock)", name, read)
	case 2:
		own = false
		g.emit("func() { %s.%sLock() }()", name, read)
	case 3:
		g.emit("tick = %d; { lock := %s.%sLock; lock() }", g.line+1, name, read)
	case 4:
		g.emit("tick = %d; if %s.%sLock(); tick > 0 { tick = tick }", g.line+1, name, read)
	}
	line := g.line
	return func(w *lockWorld) {
		mutex := lockNames[name](w)
		if own && !try {
			w.tick = line
		}
		if mutex < readLocks && (w.caller[mutex] || slices.ContainsFunc(w.held, func(h heldLock) bool { return h.mutex == mutex })) {
			w.over = !try
			return
		}
		if own {
			w.held = append(w.held, heldLock{mutex, w.tick})
		} else {
			w.held = append(w.held, heldLock{mutex, -1})
		}
	}
}

// unlock writes a statement that releases the mutex, one of several ways.
func (g *lockProgram) unlock(name string) lockStep {
	read := ""
	if strings.HasSuffix(name, ".rw") {
		read = "R"
	}
	switch g.form(10) {
	default:
		g.emit("%s.%sUnlock()", name, read)
	case 0:
		g.emit("release(%s.%sUnlock)", name, read)
	case 1:
		g.emit("func() { %s.%sUnlock() }()", name, read)
	case 2:
		g.emit("{ unlock := %s.%sUnlock; unlock() }", name, read)
	case 3:
		if read == "" {
			g.emit("{ done := make(chan int); go func() { %s.Unlock(); done <- 1 }(); <-done }", name)
			break
		}
		g.emit("func() { defer %s.RUnlock() }()", name)
	}
	return func(w *lockWorld) {
		mutex := lockNames[name](w)
		// An RUnlock releases the read lock that the actor took last.
		for i, h := range slices.Backward(w.held) {
			if h.mutex == mutex {
				w.held = slices.Delete(w.held, i, i+1)
				return
			}
		}
		if mutex >= readLocks || !w.caller[mutex] {
			w.over = true
			return
		}
		w.caller[mutex] = false
	}
}

func runSteps(w *lockWorld, steps []lockStep) {
	for _, s := range steps {
		if w.over {
			return
		}
		s(w)
	}
}

// branch writes an if statement around body.
func (g *lockProgram) branch(cond string, body func() []lockStep) lockStep {
	g.emit("if %s {", cond)
	steps := body()
	g.emit("}")
	return func(w *lockWorld) {
		if lockConds[cond](w) {
			runSteps(w, steps)
		}
	}
}

// loop writes a loop around body.
func (g *lockProgram) loop(body func() []lockStep) lockStep {
	g.emit("for range n {")
	steps := body()
	g.emit("}")
	return func(w *lockWorld) {
		for range w.n {
			runSteps(w, steps)
		}
	}
}

// block writes up to size statements of any kind.
func (g *lockProgram) block(size, depth int) []lockStep {
	var steps []lockStep
	for range 1 + g.rand.IntN(size) {
		body := func() []lockStep { return g.block(2, depth+1) }
		switch k := g.rand.IntN(16); {
		case k < 5:
			steps = append(steps, g.lock(choose(g.rand, g.names)))
		case k < 10:
			steps = append(steps, g.unlock(choose(g.rand, g.names)))
		case k < 12:
			change := choose(g.rand, g.changes)
			g.emit("%s", change)
			steps = append(steps, lockChanges[change])
		case k < 15 && depth < 2:
			steps = append(steps, g.branch(choose(g.rand, g.conds), body))
		case k == 15 && depth == 0:
			steps = append(steps, g.loop(body))
		case depth > 0 && k == 15:
			g.emit("return")
			return append(steps, func(w *lockWorld) { w.over = true })
		}
	}
	return steps
}

// randomCases holds generated programs and the calls of them.
type randomCases struct {
	funcs, calls strings.Builder
	programs     []string // the text of the program of each call
}

// add generates the program of a seed and calls it in some worlds.
func (c *randomCases) add(seed int, plain bool) {
	g := &lockProgram{rand: rand.New(rand.NewPCG(uint64(seed), 1)), plain: plain}
	theme := choose(g.rand, lockThemes)
	g.names = []string{choose(g.rand, theme.names), choose(g.rand, theme.names)}
	g.changes, g.conds = theme.changes, []string{choose(g.rand, theme.conds), choose(g.rand, theme.conds)}
	steps := g.block(6, 0)
	body := g.text.String()
	if strings.Contains(body, "*pq") {
		body = "pq := &q\n" + body
	}
	seen := map[int]bool{}
	for range 200 {
		w, text := randomWorld(g.rand)
		runSteps(w, steps)
		if w.over {
			continue
		}
		want := 0
		for _, h := range w.held {
			if h.line >= 0 {
				want = h.line
			}
		}
		if seen[want] {
			continue
		}
		seen[want] = true
		fmt.Fprintf(&c.calls, "case %d:\nwant = %d\nworld(f%d, %s)\n", len(c.programs), want, seed, text)
		c.programs = append(c.programs, fmt.Sprintf("want %d in world(%s)\n%s", want, text, body))
	}
	if len(seen) > 0 {
		fmt.Fprintf(&c.funcs, "func f%d(%s) {\n%s//sched"+"test:assert old(tick) == want\n}\n", seed, lockParams, body)
	}
}

// run compiles the programs together and makes each call.
func (c *randomCases) run(t *testing.T) {
	src := strings.NewReplacer("LOCKPARAMS", lockParams, "COUNT", fmt.Sprint(len(c.programs))).Replace(lockDecls) +
		"var want int\nfunc randomCase(i int) {\nswitch i {\n" + c.calls.String() + "}\n}\n" + c.funcs.String()
	m, err := schedtest.ModelConfig{Overlay: map[string][]byte{"old.go": []byte(src)}}.Compile(oldprogram.Setup)
	if err != nil {
		t.Fatal(err)
	}
	wrong := 0
	for i, program := range c.programs {
		if err := runOld(m, i); err != nil {
			if wrong++; wrong <= 5 {
				t.Errorf("%v\n%s", err, program)
			}
		}
	}
	t.Logf("%d of %d cases failed", wrong, len(c.programs))
}

// TestOldRandom generates programs in which several names can mean one mutex
// and calls that take or release it, and compares the lock that old uses with
// the one that a simple simulation holds. Every program of these is correct,
// so none may stop with a limitation.
func TestOldRandom(t *testing.T) {
	c := &randomCases{}
	for seed := range 4000 {
		c.add(seed, false)
	}
	c.run(t)
}

// TestOldRandomAlone compiles each program by itself. One that releases the
// lock of a caller makes the interpreter save the values of all functions.
func TestOldRandomAlone(t *testing.T) {
	for part := range 8 {
		t.Run(fmt.Sprint(part), func(t *testing.T) {
			t.Parallel()
			for seed := range 8 {
				c := &randomCases{}
				if c.add(8*seed+part, true); len(c.programs) > 0 {
					c.run(t)
				}
			}
		})
	}
}

// randomWorld returns a world and the arguments that make world build it.
func randomWorld(r *rand.Rand) (*lockWorld, string) {
	bit := func() int { return r.IntN(2) }
	w := &lockWorld{q: bit(), r: bit(), cur: bit(), after: bit(), p: r.IntN(4), i: bit(), n: r.IntN(3), off: bit(),
		all: [2]int{bit(), bit()}, m: [2]int{bit(), bit()}, c: bit() == 0, d: bit() == 0}
	for i := range w.caller {
		w.caller[i] = r.IntN(4) == 0
	}
	return w, fmt.Sprintf("%d, %d, %d, %d, %d, %d, %d, %d, %#v, %#v, %t, %t, %#v", w.q, w.r, w.cur, w.after, w.p, w.i, w.n, w.off, w.all, w.m, w.c, w.d, w.caller)
}
