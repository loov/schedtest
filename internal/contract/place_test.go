package contract

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

// lockDecls are the types and helpers of the programs that TestOldPlaceRandom
// generates.
const lockDecls = decls + `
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
	over   bool // the program returned, blocked or panicked
}

// heldLock is a mutex that the function holds and the line that took it.
type heldLock struct{ mutex, line int }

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
}

func (g *lockProgram) emit(format string, args ...any) int {
	fmt.Fprintf(&g.text, format+"\n", args...)
	g.line++
	return g.line
}

func pick[T any](r *rand.Rand, list []T) T { return list[r.IntN(len(list))] }

func (g *lockProgram) lock(name string) lockStep {
	line := g.emit("%s.Lock()", name)
	return func(w *lockWorld) {
		mutex := lockNames[name](w)
		if w.caller[mutex] || slices.ContainsFunc(w.held, func(h heldLock) bool { return h.mutex == mutex }) {
			w.over = true
			return
		}
		w.held = append(w.held, heldLock{mutex, line})
	}
}

func (g *lockProgram) unlock(name string) lockStep {
	g.emit("%s.Unlock()", name)
	return func(w *lockWorld) {
		mutex := lockNames[name](w)
		if i := slices.IndexFunc(w.held, func(h heldLock) bool { return h.mutex == mutex }); i >= 0 {
			w.held = slices.Delete(w.held, i, i+1)
		} else if w.caller[mutex] {
			w.caller[mutex] = false
		} else {
			w.over = true
		}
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
			steps = append(steps, g.lock(pick(g.rand, g.names)))
		case k < 10:
			steps = append(steps, g.unlock(pick(g.rand, g.names)))
		case k < 12:
			change := pick(g.rand, g.changes)
			g.emit("%s", change)
			steps = append(steps, lockChanges[change])
		case k < 15 && depth < 2:
			steps = append(steps, g.branch(pick(g.rand, g.conds), body))
		case k == 15 && depth == 0:
			steps = append(steps, g.loop(body))
		case depth > 0 && k == 15:
			g.emit("return")
			return append(steps, func(w *lockWorld) { w.over = true })
		}
	}
	return steps
}

// places runs steps in random worlds and returns each line where the lock
// that is held at the end was taken, or entry when there is none.
func places(r *rand.Rand, steps []lockStep, entry int) map[int]bool {
	lines := map[int]bool{}
	for range 200 {
		bit := func() int { return r.IntN(2) }
		w := &lockWorld{q: bit(), r: bit(), cur: bit(), after: bit(), p: r.IntN(4), i: bit(), n: r.IntN(3), off: bit(),
			all: [2]int{bit(), bit()}, m: [2]int{bit(), bit()}, c: bit() == 0, d: bit() == 0}
		for i := range w.caller {
			w.caller[i] = r.IntN(4) == 0
		}
		runSteps(w, steps)
		if w.over {
			continue
		}
		line := entry
		if len(w.held) > 0 {
			line = w.held[len(w.held)-1].line
		}
		lines[line] = true
	}
	return lines
}

// TestOldPlaceRandom generates programs in which several names can mean one
// mutex, runs them, and compares the lock that is held at the assert with the
// place where the rewrite saves an old value. A load error is always allowed,
// but not for every program that has one place.
func TestOldPlaceRandom(t *testing.T) {
	const count = 4000
	wrong, single, placed := 0, 0, 0
	for seed := range count {
		g := &lockProgram{rand: rand.New(rand.NewPCG(uint64(seed), 1)), line: lineOf(lockDecls+"@", "@") - 1}
		theme := pick(g.rand, lockThemes)
		g.names = []string{pick(g.rand, theme.names), pick(g.rand, theme.names)}
		g.changes, g.conds = theme.changes, []string{pick(g.rand, theme.conds), pick(g.rand, theme.conds)}
		entry := g.emit("func f(%s) {", lockParams)
		mark := g.text.Len()
		steps := g.block(6, 0)
		body := g.text.String()[mark:]
		first := "\n"
		if strings.Contains(body, "*pq") {
			first = "pq := &q\n"
		}
		// The first line of the body is on the line of the function.
		code := lockDecls + strings.TrimSuffix(g.text.String()[:mark], "\n") + strings.TrimSuffix(first, "\n") + "\n" + body +
			"//schedtest:assert old(1) == 1\n}\n"
		lines := places(g.rand, steps, entry)
		if len(lines) == 0 {
			continue
		}
		out, err := rewrite(t, "", code)
		if len(lines) == 1 {
			single++
		}
		if err != nil {
			if !strings.Contains(err.Error(), ": old ") {
				t.Fatalf("seed %d: %v\n%s", seed, err, code[len(lockDecls):])
			}
			continue
		}
		if len(lines) == 1 {
			placed++
		}
		if got := lineOf(out, "schedtest_old1"); len(lines) > 1 || !lines[got] {
			if wrong++; wrong <= 5 {
				t.Errorf("seed %d: saved on line %d, but the lock is from %v (the function starts on line %d)\n%s", seed, got, lines, entry, code[len(lockDecls):])
			}
		}
	}
	t.Logf("%d wrong places, %d of %d programs with one place loaded", wrong, placed, single)
	if placed*5 < single*4 {
		t.Errorf("only %d of %d programs with one place loaded", placed, single)
	}
}

// TestOldPlaceSimple generates programs that take and release their locks in
// pairs, some of them under a condition, and wants all of them to load.
func TestOldPlaceSimple(t *testing.T) {
	names := []string{"q.mu", "q.other", "r.mu", "l.cur.mu", "all[i].mu", "locks[0]"}
	const count = 500
	for seed := range count {
		r := rand.New(rand.NewPCG(uint64(seed), 2))
		var before, after []string
		line := lineOf(lockDecls+"@", "@")
		emit := func(text string) {
			before = append(before, text)
			line += strings.Count(text, "\n")
		}
		saved := line
		order := r.Perm(len(names))
		around := false
		for _, i := range order[:2+r.IntN(3)] {
			if around {
				break // rw is free only once
			}
			name := names[i]
			switch cond := pick(r, []string{"c", "!c", "d", "q != r", "r == q"}); r.IntN(6) {
			case 0: // held at the assert
				emit(name + ".Lock()\n")
				saved = line
				if r.IntN(2) == 0 {
					emit("defer " + name + ".Unlock()\n")
				} else {
					after = append(after, name+".Unlock()\n")
				}
			case 1:
				emit(name + ".Lock()\n_ = l.look()\n" + name + ".Unlock()\n")
			case 2:
				emit("if " + cond + " {\n" + name + ".Lock()\n" + name + ".Unlock()\n}\n")
			case 3:
				emit("for range n {\n" + name + ".Lock()\n" + name + ".Unlock()\n}\n")
			case 4: // a second lock under a condition, around another one
				emit("if " + cond + " {\n" + name + ".Lock()\n}\n")
				emit("rw.Lock()\n")
				saved = line
				emit("if " + cond + " {\n" + name + ".Unlock()\n}\n")
				after = append(after, "rw.Unlock()\n")
				around = true
			case 5:
				emit(name + ".Lock()\nif " + cond + " {\n" + name + ".Unlock()\nreturn\n}\n" + name + ".Unlock()\n")
			}
		}
		slices.Reverse(after)
		code := lockDecls + "func f(rw *sync.RWMutex, " + lockParams + ") {\n" + strings.Join(before, "") +
			"//schedtest:assert old(1) == 1\n" + strings.Join(after, "") + "}\n"
		out, err := rewrite(t, "", code)
		if err != nil {
			t.Errorf("seed %d: %v\n%s", seed, err, code[len(lockDecls):])
		} else if got := lineOf(out, "schedtest_old1"); got != saved {
			t.Errorf("seed %d: saved on line %d, want %d\n%s", seed, got, saved, code[len(lockDecls):])
		}
		if t.Failed() {
			return
		}
	}
}

// TestOldPlaceNames checks programs with several names for one mutex, and
// names that begin to mean another one.
func TestOldPlaceNames(t *testing.T) {
	checkPlaces(t, lockDecls, namePlaces)
}

// namePlaces are the cases of TestOldPlaceNames.
var namePlaces = []placeTest{
	{name: "two names in turn", want: "nothing tells which lock", code: `
func f(q *queue) {
	r := q
	r.mu.Lock()
	q.mu.Unlock()
	q.mu.Lock()
	r.mu.Unlock()
	//schedtest:assert old(1) == 1
}`},
	{name: "two names in turn in a loop", want: "nothing tells which lock", code: `
func f(q, r *queue, n int) {
	for range n {
		r.mu.Lock()
		q.mu.Unlock()
	}
	q.mu.Lock()
	r.mu.Unlock()
	//schedtest:assert old(1) == 1
}`},
	{name: "copy of a slice", want: "nothing tells which lock", code: `
func f(l *list) {
	locks := l.locks
	locks[0].Lock()
	l.locks[0].Unlock()
	//schedtest:assert old(1) == 1
}`},
	{name: "part of a slice", want: "nothing tells which lock", code: `
func f(l *list) {
	l.locks[1:][0].Lock()
	l.locks[1].Unlock()
	//schedtest:assert old(1) == 1
}`},
	{name: "range over a slice", want: "nothing tells which lock", code: `
func f(l *list) {
	for i := range l.locks {
		l.locks[i].Lock()
	}
	l.locks[0].Unlock()
	//schedtest:assert old(1) == 1
}`},
	{name: "explicit dereference", want: "nothing tells which lock", code: `
func f(q *queue) {
	p := &q.mu
	(*p).Lock()
	q.mu.Unlock()
	//schedtest:assert old(1) == 1
}`},
	{name: "locker", want: "nothing tells which lock", code: `
func f(q *queue) {
	var p sync.Locker = &q.mu
	p.Lock()
	q.mu.Unlock()
	//schedtest:assert old(1) == 1
}`},
	{name: "read side of a lock", want: "nothing tells which lock", code: `
func f(q *queue) {
	q.rw.RLocker().Lock()
	q.rw.RUnlock()
	//schedtest:assert old(1) == 1
}`},
	{name: "element and its subscript change together", want: "nothing tells which lock", code: `
func f(q *queue, all []*queue, i int) {
	q.mu.Lock()
	all[i], i = q, 1-i
	all[i].mu.Unlock()
	//schedtest:assert old(1) == 1
}`},
	{name: "mutex around another one", want: "nothing tells which lock", code: `
type outer struct{ q *queue }
func (o outer) Lock()   { o.q.mu.Lock() }
func (o outer) Unlock() { o.q.mu.Unlock() }
func f(o outer, q *queue) {
	o.Lock()
	q.mu.Unlock()
	//schedtest:assert old(1) == 1
}`},
	{name: "two keys of a struct type", code: `
func f(m map[key]*queue) {
	m[key{1}].mu.Lock()
	m[key{2}].mu.Lock() // saved
	m[key{1}].mu.Unlock()
	//schedtest:assert old(1) == 1
}`},
	{name: "one key of a struct type", code: `
func f(m map[key]*queue) { // saved
	m[key{1}].mu.Lock()
	m[key{1}].mu.Unlock()
	//schedtest:assert old(1) == 1
}`},
	{name: "released under a missing condition", want: "nothing tells which lock", code: `
func f(q, to *queue) {
	q.mu.Lock()
	if q != to {
		to.mu.Lock()
	}
	to.mu.Unlock()
	//schedtest:assert old(1) == 1
}`},
	{name: "released under another condition", want: "depends on which path reached it", code: `
func f(q, to *queue, c bool) {
	q.mu.Lock()
	if q != to {
		to.mu.Lock()
	}
	if c {
		to.mu.Unlock()
	}
	//schedtest:assert old(1) == 1
}`},
	{name: "released under a changed condition", want: "depends on which path reached it", code: `
func f(q, to *queue, c bool) {
	q.mu.Lock()
	if c {
		to.mu.Lock()
	}
	c = !c
	if c {
		to.mu.Unlock()
	}
	//schedtest:assert old(1) == 1
}`},
	{name: "released under the opposite condition", code: `
func f(q, to *queue) {
	q.mu.Lock() // saved
	if to != q {
		to.mu.Lock()
	}
	if q == to {
	} else {
		to.mu.Unlock()
	}
	//schedtest:assert old(1) == 1
}`},
	{name: "released in the same case", code: `
func f(q, to *queue, kind int) {
	q.mu.Lock() // saved
	switch kind {
	case 1:
		to.mu.Lock()
	}
	q.n++
	switch kind {
	case 1:
		to.mu.Unlock()
	}
	//schedtest:assert old(1) == 1
}`},
	{name: "condition on a field", code: `
func f(q *queue) {
	if q.next != nil {
		q.next.mu.Lock()
	}
	q.mu.Lock() // saved
	if q.next != nil {
		q.next.mu.Unlock()
	}
	//schedtest:assert old(1) == 1
}`},
	{name: "field that a method changes", want: "nothing tells which lock", code: `
func f(l *list) {
	l.cur.mu.Lock()
	l.advance()
	l.cur.mu.Unlock()
	//schedtest:assert old(1) == 1
}`},
	{name: "field that a method changes through another", want: "nothing tells which lock", code: `
func f(l *list) {
	l.cur.mu.Lock()
	l.skip()
	l.cur.mu.Unlock()
	//schedtest:assert old(1) == 1
}`},
	{name: "field that a call can change", want: "nothing tells which lock", code: `
func f(l *list, next func()) {
	l.cur.mu.Lock()
	next()
	l.cur.mu.Unlock()
	//schedtest:assert old(1) == 1
}`},
	{name: "field that another actor can change", want: "nothing tells which lock", code: `
func f(l *list, done chan int) {
	l.cur.mu.Lock()
	<-done
	l.cur.mu.Unlock()
	//schedtest:assert old(1) == 1
}`},
	{name: "field that a function gets the address of", want: "nothing tells which lock", code: `
func move(q **queue) { *q = (*q).next }
func f(l *list) {
	l.cur.mu.Lock()
	move(&l.cur)
	l.cur.mu.Unlock()
	//schedtest:assert old(1) == 1
}`},
	{name: "struct that a function replaces", want: "nothing tells which lock", code: `
func f(l *list) {
	l.cur.mu.Lock()
	reset(l)
	l.cur.mu.Unlock()
	//schedtest:assert old(1) == 1
}`},
	{name: "struct that a write replaces", want: "nothing tells which lock", code: `
func f(l *list) {
	l.cur.mu.Lock()
	*l = list{cur: l.after}
	l.cur.mu.Unlock()
	//schedtest:assert old(1) == 1
}`},
	{name: "struct variable that a literal assigns", want: "nothing tells which lock", code: `
type holder struct{ q *queue }
func f(q, r *queue) {
	h := holder{q}
	swap := func() { h = holder{r} }
	h.q.mu.Lock()
	swap()
	h.q.mu.Unlock()
	//schedtest:assert old(1) == 1
}`},
	{name: "pointer to the pointer", want: "nothing tells which lock", code: `
func f(q, other *queue) {
	p := &q
	q.mu.Lock()
	*p = other
	q.mu.Unlock()
	//schedtest:assert old(1) == 1
}`},
	{name: "guard released in between", want: "nothing tells which lock", code: `
func f(l *list, q *queue) {
	q.mu.Lock()
	l.cur.mu.Lock()
	q.mu.Unlock()
	q.mu.Lock()
	l.cur.mu.Unlock()
	q.mu.Unlock()
	//schedtest:assert old(1) == 1
}`},
	{name: "call that changes nothing", code: `
func f(l *list) { // saved
	l.cur.mu.Lock()
	l.cur.n = l.look() + len(l.locks)
	l.cur.mu.Unlock()
	//schedtest:assert old(1) == 1
}`},
	{name: "call that changes another field", code: `
func f(l *list, q *queue) { // saved
	q.next.mu.Lock()
	l.advance()
	q.next.mu.Unlock()
	//schedtest:assert old(1) == 1
}`},
	{name: "mutex of a package variable", code: `
var global sync.Mutex
func f(work func(), b []int32) { // saved
	global.Lock()
	work()
	b[0] = 1
	global.Unlock()
	//schedtest:assert old(1) == 1
}`},
	{name: "lock of a condition variable", code: `
func f(q *queue, work func()) { // saved
	q.cond.L.Lock()
	work()
	q.cond.L.Unlock()
	//schedtest:assert old(1) == 1
}`},
	{name: "result of a method", code: `
func f(l *list, k string) { // saved
	l.shard(k).mu.Lock()
	_ = l.look()
	l.shard(k).mu.Unlock()
	//schedtest:assert old(1) == 1
}`},
	{name: "subscript with a call around a loop", code: `
func f(l *list, k string, xs []int) { // saved
	l.locks[len(k)%4].Lock()
	for i := range xs {
		_ = i
	}
	l.locks[len(k)%4].Unlock()
	//schedtest:assert old(1) == 1
}`},
	{name: "next lock before the variable moves", code: `
func f(q *queue) {
	q.mu.Lock()
	for q.next != nil {
		q.next.mu.Lock() // saved
		q.mu.Unlock()
		q = q.next
		//schedtest:assert old(1) == 1
	}
	q.mu.Unlock()
}`},
	{name: "released after the variable moves", code: `
func f(q *queue) { // saved
	q.mu.Lock()
	first, second := q, q.next
	q, second = second, q
	first.mu.Unlock()
	//schedtest:assert old(1) == 1
}`},
	{name: "dereferenced and not", code: `
func f(p *sync.Mutex, q *queue) { // saved
	p.Lock()
	(*p).Unlock()
	q.mu.Lock()
	(&(*q).mu).Unlock()
	//schedtest:assert old(1) == 1
}`},
	{name: "variable of a type switch", want: "is not held on every path", code: `
func f(all []any) {
	for _, x := range all {
		switch q := x.(type) {
		case *queue:
			q.mu.Unlock()
			q.mu.Lock()
		}
	}
	//schedtest:assert old(1) == 1
}`},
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
	q.mu.Lock() // saved
	//schedtest:assert old(1) == 1
}`},
}
