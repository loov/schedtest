package modeltest

import (
	"fmt"
	"math/rand/v2"
	"regexp"
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

// The programs in this file fail for one position of a lane. Three workers run
// from actor F on. What names the lane there is a number that a closure, a timer
// or another actor keeps, the result of a comparison, or a copy of all slots.
// Each program gives symmetry a chance to merge states that differ in this.

const originHelpers = carryHelpers + `
type place struct {
	n     int
	ready bool
	e     error
}
type table struct {
	slots [3]place
	total int
}
type tables interface {
	copied() table
	read() [3]place
	like([3]place) bool
}
type box struct {
	t *table
	k int
}
type chosen struct{ n, k int }
type handle struct {
	slots []place
	i     int
}
type wrapped struct{ e error }
type box2 struct {
	k int
	f func() int
}

func (t *table) copied() table        { return *t }
func (t *table) read() [3]place        { return t.slots }
func (t *table) like(x [3]place) bool  { return t.slots == x }
func (h handle) val() int             { return h.slots[h.i].n }
func (h *handle) ref() int            { return h.val() }
func (w wrapped) Error() string       { return "wrapped" }
func (w wrapped) Unwrap() error       { return w.e }
func hook(slots []place, i int) func() int { return func() int { return slots[i].n } }
func constant[T any](v T) func() T    { return func() T { return v } }
func watch(mu *sync.Mutex, slots []place, done *int, i, want int) {
	mu.Lock()
	defer mu.Unlock()
	if *done == 1 && slots[i].n == want {
		panic("asymmetric")
	}
}
`

// hookScenario lets the first worker leave a function that reads its slot. An
// actor that runs it fails if it gives a certain number after one worker is done.
const hookScenario = `
func s%d(s *schedtest.Scenario) {
	const F = %d
	var mu sync.Mutex
	slots, total, done := make([]place, 3), 0, 0
	%s
	for range F { s.Go("idle", func(*schedtest.Actor) {}) }
	for i := range 3 {
		id := worker(i + F)
		s.Go("worker", func(a *schedtest.Actor) {
			mu.Lock()
			total++
			if total == 1 {
				%s
			}
			mu.Unlock()
			mu.Lock()
			slots[id-F].n = 1
			done++
			mu.Unlock()
		})
	}
	s.Go("reader", func(a *schedtest.Actor) {
		mu.Lock()
		defer mu.Unlock()
		if done == 1 {
			if f := %s; f != nil && f() == %d {
				panic("asymmetric")
			}
		}
	})
	schedtest.Lanes(s, F, slots)
}
`

// hookCopies lists functions that read the slot of the worker id by a number that
// they capture, after some code. N is the number of the slot.
var hookCopies = [][2]string{
	{"", "func() int { return slots[id-F].n }"},
	{"i := id", "func() int { return slots[i-F].n }"},
	{"i := int(id)", "func() int { return slots[i-F].n }"},
	{"i := a.Index()", "func() int { return slots[i-F].n }"},
	{"i := N", "func() int { return slots[i].n }"},
	{"i := N; at := &i", "func() int { return slots[*at].n }"},
	{"held := chosen{N, 1}", "func() int { return slots[held.n].n }"},
	{"held := &chosen{1, N}", "func() int { return slots[held.k].n }"},
	{"held := [2]int{1, N}", "func() int { return slots[held[1]].n }"},
	{"", "hook(slots, N)"},
	{"", "handle{slots, N}.val"},
	{"", "(&handle{slots, N}).ref"},
	{"i := N; g := func() int { return i }", "func() int { return slots[g()].n }"},
	{"g := constant(N)", "func() int { return slots[g()].n }"},
	{"i := N; g := func() int { return slots[i].n }", "func() int { return g() }"},
	{"var g func(int) int; i := N; g = func(k int) int { if k > 0 { return g(k-1) }; return slots[i].n }", "func() int { return g(1) }"},
	// The scan has to follow the function through a struct or an array.
	{"i := N", "pairOf(func() int { return slots[i].n })[1]"},
	{"i := N", "any(with[func() int]{func() int { return slots[i].n }, 1}).(with[func() int]).v"},
	{"i := N; one, two := with[func() int]{func() int { return slots[i].n }, 1}, with[func() int]{func() int { return slots[i].n + 0 }, 1}; if done > 5 { one = two }", "one.v"},
	{"i := N", "func() (f func() int) { defer func() { f = recover().(with[func() int]).v }(); panic(with[func() int]{func() int { return slots[i].n }, 1}) }()"},
}

// hookPlaces lists where the worker leaves the function V, and how the reader gets
// it.
var hookPlaces = [][3]string{
	{"var H func() int", "H = V", "H"},
	{"var H box2", "H.f = V", "H.f"},
	{"H := &box2{}", "H.f = V", "H.f"},
	{"H := map[string]func() int{}", "H[\"x\"] = V", "H[\"x\"]"},
	{"var H []func() int", "H = append(H, V)", "func() func() int { if len(H) == 0 { return nil }; return H[0] }()"},
	{"H := make(chan func() int, 1)", "H <- V", "func() func() int { select { case f := <-H: return f; default: return nil } }()"},
	{"var H atomic.Value", "H.Store(V)", "func() func() int { f, _ := H.Load().(func() int); return f }()"},
	{"var H atomic.Pointer[box2]", "H.Store(&box2{f: V})", "func() func() int { if p := H.Load(); p != nil { return p.f }; return nil }()"},
	{"var H sync.Map", "H.Store(1, V)", "func() func() int { x, _ := H.Load(1); f, _ := x.(func() int); return f }()"},
	{"var H func() int", "H = sync.OnceValue(V)", "H"},
	{"var H func() int", "H = constant(V)()", "H"},
}

// hookRuns lists how the worker lets another actor run the function V. WANT is the
// number that makes it fail.
var hookRuns = []string{
	"f := V; time.AfterFunc(time.Second, func() { mu.Lock(); defer mu.Unlock(); if done == 1 && f() == WANT { panic(\"asymmetric\") } })",
	"f := V; go func() { mu.Lock(); defer mu.Unlock(); if done == 1 && f() == WANT { panic(\"asymmetric\") } }()",
	"f := V; var wg sync.WaitGroup; wg.Go(func() { mu.Lock(); defer mu.Unlock(); if done == 1 && f() == WANT { panic(\"asymmetric\") } })",
	"f := V; ctx, cancel := context.WithCancel(context.Background()); context.AfterFunc(ctx, func() { mu.Lock(); defer mu.Unlock(); if done == 1 && f() == WANT { panic(\"asymmetric\") } }); cancel()",
}

// indexRuns lets another actor take steps with the number N of the slot itself.
var indexRuns = []string{
	"time.AfterFunc(time.Second, func() { k := N; mu.Lock(); defer mu.Unlock(); if done == 1 && slots[k].n == WANT { panic(\"asymmetric\") } })",
	"time.AfterFunc(time.Second, func() { k := id; mu.Lock(); defer mu.Unlock(); if done == 1 && slots[k-F].n == WANT { panic(\"asymmetric\") } })",
	"i := N; time.AfterFunc(time.Second, func() { k := i; mu.Lock(); defer mu.Unlock(); if done == 1 && slots[k].n == WANT { panic(\"asymmetric\") } })",
	"i := N; time.AfterFunc(time.Second, func() { mu.Lock(); defer mu.Unlock(); if done == 1 && slots[i].n == WANT { panic(\"asymmetric\") } })",
	"x := &chosen{1, N}; time.AfterFunc(time.Second, func() { p := x; mu.Lock(); defer mu.Unlock(); if done == 1 && slots[p.k].n == WANT { panic(\"asymmetric\") } })",
	"i := N; time.AfterFunc(time.Second, func() { watch(&mu, slots, &done, i, WANT) })",
	"i := N; time.AfterFunc(time.Second, func() { defer watch(&mu, slots, &done, i, WANT); mu.Lock(); mu.Unlock() })",
	"time.AfterFunc(time.Second, func() { defer watch(&mu, slots, &done, N, WANT); mu.Lock(); mu.Unlock() })",
	"i := N; time.AfterFunc(time.Second, func() { p := &chosen{1, i}; mu.Lock(); defer mu.Unlock(); if done == 1 && slots[p.k].n == WANT { panic(\"asymmetric\") } })",
	"i := N; time.AfterFunc(time.Second, func() { k := i; f := func() int { return slots[k].n }; mu.Lock(); defer mu.Unlock(); if done == 1 && f() == WANT { panic(\"asymmetric\") } })",
	"i := N; time.AfterFunc(time.Second, func() { time.AfterFunc(time.Second, func() { watch(&mu, slots, &done, i, WANT) }) })",
	"go watch(&mu, slots, &done, N, WANT)",
	"i := N; go func() { watch(&mu, slots, &done, i, WANT) }()",
	"go func(k int) { mu.Lock(); defer mu.Unlock(); if done == 1 && slots[k].n == WANT { panic(\"asymmetric\") } }(N)",
	"go func(k worker) { mu.Lock(); defer mu.Unlock(); if done == 1 && slots[k-F].n == WANT { panic(\"asymmetric\") } }(id)",
	"i := N; var o sync.Once; go func() { o.Do(func() { watch(&mu, slots, &done, i, WANT) }) }()",
}

// choiceScenario lets an actor choose a slot, and take a mark from it if it has
// one. It fails if the worker of that slot is the one that is done or is not.
const choiceScenario = `
func s%d(s *schedtest.Scenario) {
	const F, base = %d, %d
	var mu sync.Mutex
	slots, total, done := make([]place, 3), 0, 0
	work, start := make(chan int), make(chan int)
	%s
	choose := func(a *schedtest.Actor) {
		<-work
		k := %s
		mu.Lock()
		if !slots[k].ready {
			mu.Unlock()
			return
		}
		slots[k].ready = false
		mu.Unlock()
		mu.Lock()
		if done == 1 && slots[k].n == %d {
			panic("asymmetric")
		}
		mu.Unlock()
	}
	const inside = %t
	for i := range F {
		s.Go("other", func(a *schedtest.Actor) {
			if i > 0 {
				<-start
			} else if close(start); !inside {
				choose(a)
			}
		})
	}
	for i := range 3 {
		id := worker(i + base)
		s.Go("worker", func(a *schedtest.Actor) {
			mu.Lock()
			total++
			turn := total
			slots[id-base].ready = turn == 2
			if total == 3 {
				close(work)
			}
			mu.Unlock()
			if inside && turn == 1 {
				choose(a)
				return
			}
			mu.Lock()
			slots[id-base].n = 1
			done++
			mu.Unlock()
		})
	}
	schedtest.Lanes(s, F, slots)
}
`

var choices = []string{
	"a.Choose(\"slot\", len(slots))",
	"worker(a.Choose(\"slot\", len(slots)))",
	"int64(a.Choose(\"slot\", len(slots)))",
	"uint8(worker(a.Choose(\"slot\", 3)))",
	"keep(worker(a.Choose(\"slot\", len(slots))))",
	"worker(a.ChooseNamed(\"slot\", []string{\"a\", \"b\", \"c\"}))",
	"func() worker { x := worker(a.Choose(\"slot\", 3)); return x }()",
}

// compareScenario lets each worker compare its slot with one that setup left in H.
const compareScenario = `
func s%d(s *schedtest.Scenario) {
	var mu sync.Mutex
	slots, total, done := make([]place, 3), 0, 0
	_ = done
	for i := range slots {
		slots[i].e = errors.New("a")
	}
	%s
	_ = &H
	for id := range worker(3) {
		s.Go("worker", func(a *schedtest.Actor) {
			mu.Lock()
			total++
			slots[id].n = 1
			if %s && total == %d {
				panic("asymmetric")
			}
			mu.Unlock()
		})
	}
	schedtest.Lanes(s, 0, slots)
}
`

// comparisons lists what setup leaves behind, and conditions that hold for the
// last worker alone.
var comparisons = [][2]string{
	{"var H atomic.Pointer[place]; H.Store(&slots[2])", "H.CompareAndSwap(&slots[id], nil)"},
	{"var H atomic.Pointer[place]; H.Store(&slots[2])", "H.CompareAndSwap(&slots[id], &slots[id])"},
	{"var H atomic.Pointer[place]; H.Store(&slots[2])", "func() bool { p := &H; ok := p.CompareAndSwap(&slots[id], nil); return ok }()"},
	{"var H atomic.Pointer[place]; H.Store(&slots[2])", "func(p *atomic.Pointer[place]) bool { return p.CompareAndSwap(&slots[id], nil) }(&H)"},
	{"var H atomic.Pointer[place]; H.Store(&slots[2])", "H.Load() == &slots[id]"},
	{"var H atomic.Pointer[place]; H.Store(&slots[2])", "func() bool { p := H.Swap(nil); H.Store(p); return p == &slots[id] }()"},
	{"var H atomic.Pointer[int]; H.Store(&slots[2].n)", "H.CompareAndSwap(&slots[id].n, nil)"},
	{"var H atomic.Value; H.Store(&slots[2])", "H.CompareAndSwap(&slots[id], &slots[id])"},
	{"var H atomic.Value; H.Store(slots[2].e)", "H.CompareAndSwap(slots[id].e, slots[id].e)"},
	{"H := &struct { p atomic.Pointer[place]; k int }{}; H.p.Store(&slots[2])", "H.p.CompareAndSwap(&slots[id], nil)"},
	{"var H [2]atomic.Pointer[place]; H[1].Store(&slots[2])", "H[1].CompareAndSwap(&slots[id], nil)"},
	{"H := make([]atomic.Pointer[place], 2); H[1].Store(&slots[2])", "H[total*0+1].CompareAndSwap(&slots[id], nil)"},
	{"H := map[string]*atomic.Pointer[place]{\"x\": new(atomic.Pointer[place])}; H[\"x\"].Store(&slots[2])", "H[\"x\"].CompareAndSwap(&slots[id], nil)"},
	{"var p atomic.Pointer[place]; p.Store(&slots[2]); var H *atomic.Pointer[place]", "func() bool { H = &p; return H.CompareAndSwap(&slots[id], nil) }()"},
	{"var H sync.Map; H.Store(1, &slots[2])", "H.CompareAndSwap(1, &slots[id], nil)"},
	{"var H sync.Map; H.Store(1, &slots[2])", "H.CompareAndDelete(1, &slots[id])"},
	{"H := fmt.Errorf(\"x: %%w\", slots[2].e)", "errors.Is(H, slots[id].e)"},
	{"H := errors.Join(errors.New(\"b\"), slots[2].e)", "errors.Is(H, slots[id].e)"},
	{"H := fmt.Errorf(\"y: %%w\", fmt.Errorf(\"x: %%w\", slots[2].e))", "errors.Is(H, slots[id].e)"},
	{"H := []error{fmt.Errorf(\"x: %%w\", slots[2].e)}", "errors.Is(H[0], slots[id].e)"},
	{"H := error(wrapped{slots[2].e})", "errors.Is(H, slots[id].e)"},
	{"H := fmt.Errorf(\"x: %%w\", slots[2].e)", "errors.Unwrap(H) == slots[id].e"},
	{"H := fmt.Errorf(\"x: %%w\", wrapped{slots[2].e})", "func() bool { var w wrapped; return errors.As(H, &w) && w.e == slots[id].e }()"},
	{"H := fmt.Errorf(\"x: %%w\", wrapped{slots[2].e})", "func() bool { var w wrapped; errors.As(H, &w); return w.e == slots[id].e }()"},
	{"H := error(wrapped{slots[2].e})", "func() bool { var w wrapped; errors.As(H, &w); return w.e == slots[id].e }()"},
	{"H := error(wrapped{failure[*place]{&slots[2]}})", "func() bool { var w failure[*place]; errors.As(H, &w); return w.v == &slots[id] }()"},
	{"H := error(&failure[*place]{&slots[2]})", "func() bool { var w *failure[*place]; errors.As(H, &w); return w.v == &slots[id] }()"},
	{"H := []*place{&slots[2]}", "slices.Contains(H, &slots[id])"},
	{"H := struct{ l []*place }{[]*place{&slots[2]}}", "func() bool { l := H.l; H.l = l; return slices.Contains(H.l, &slots[id]) }()"},
	{"H := make(chan *place, 1); H <- &slots[2]", "func() bool { select { case p := <-H: H <- p; return p == &slots[id]; default: return false } }()"},
	{"H := context.WithValue(context.Background(), 1, slots[2].e)", "H.Value(1) == slots[id].e"},
}

// tableScenario keeps the slots in an array. The reader looks at all of them at
// once.
const tableScenario = `
func s%d(s *schedtest.Scenario) {
	var mu sync.Mutex
	t, done := &table{}, 0
	_ = done
	%s
	for id := range worker(3) {
		s.Go("worker", func(a *schedtest.Actor) {
			mu.Lock()
			t.slots[id].n = 1
			t.total++
			mu.Unlock()
		})
	}
	s.Go("reader", func(a *schedtest.Actor) {
		mu.Lock()
		defer mu.Unlock()
		if (%s) && t.total == 1 {
			panic("asymmetric")
		}
	})
	schedtest.Lanes(s, 0, t.slots[:])
}
`

// tablePointers lists what setup does, and pointers to the table.
var tablePointers = [][2]string{
	{"", "t"},
	{"H := t", "H"},
	{"var H atomic.Pointer[table]; H.Store(t)", "H.Load()"},
	{"var H atomic.Value; H.Store(t)", "H.Load().(*table)"},
	{"var H sync.Map; H.Store(1, t)", "func() *table { x, _ := H.Load(1); return x.(*table) }()"},
	{"var H *table", "func() *table { H = t; return H }()"},
	{"H := &box{t, 1}", "func() *table { H.t = t; return H.t }()"},
	{"H := make(chan *table, 1); H <- t", "<-H"},
	{"H := make(chan box, 1); H <- box{t, 1}", "(<-H).t"},
	{"H := map[string]*table{\"x\": t}", "H[\"x\"]"},
	{"H := any(t)", "H.(*table)"},
	{"H := []any{1, t}", "H[1].(*table)"},
	{"H := []*table{t}", "H[t.total*0]"},
	{"H := map[int]func() *table{1: func() *table { return t }}", "H[1]()"},
	{"H := context.WithValue(context.Background(), 1, t)", "H.Value(1).(*table)"},
}

// tableUses lists conditions on the table P that hold only if the last worker ran.
var tableUses = []string{
	"(P).slots[2].n == 1",
	"func() bool { x := *(P); return x.slots[2].n == 1 }()",
	"func() bool { x := (P).slots; return x[2].n == 1 }()",
	"(P).copied().slots[2].n == 1",
	"(P).read()[2].n == 1",
	"(P).slots == [3]place{2: {n: 1}}",
	"*(P) == table{[3]place{2: {n: 1}}, 1}",
	"tables(P).read()[2].n == 1",
	"tables(P).like([3]place{2: {n: 1}})",
	"func() bool { k := 0; for i, x := range (P).slots { if x.n == 1 { k = i } }; return k == 2 }()",
	"func() bool { k := 0; x := (P).read(); for i := range x { if x[i].n == 1 { k = i } }; return k == 2 }()",
	"func() bool { x := (P).slots[:]; return x[2].n == 1 }()",
	"func() bool { x := slices.Clone((P).slots[:]); return x[2].n == 1 }()",
	"func() bool { var x [3]place; copy(x[:], (P).slots[:]); return x[2].n == 1 }()",
	"func() bool { x := new(table); *x = *(P); return x.slots[2].n == 1 }()",
}

// originPrograms lists programs by what names the lane in them.
// Those of the numbers in want fail if the slot has this number. No slot has 2.
func originPrograms(wants ...int) map[string][]string {
	out := map[string][]string{}
	add := func(kind, format string, args ...any) {
		out[kind] = append(out[kind], fmt.Sprintf(format, append([]any{len(out[kind])}, args...)...))
	}
	number := func(code string) string { return strings.ReplaceAll(code, "N", "(int(id)-F)") }
	fill := func(code, v string) string { return carriedValue.ReplaceAllLiteralString(code, v) }
	for _, want := range wants {
		wanted := func(code string) string { return strings.ReplaceAll(code, "WANT", fmt.Sprint(want)) }
		for i, c := range hookCopies {
			for k, p := range hookPlaces {
				add("hook", hookScenario, (i+k)%2, p[0], number(c[0])+"; "+fill(p[1], number(c[1])), p[2], want)
			}
			for k, run := range hookRuns {
				add("run", hookScenario, (i+k)%2, "", number(c[0])+"; "+fill(wanted(run), number(c[1])), "(func() int)(nil)", want)
			}
		}
		for i, run := range indexRuns {
			add("index", hookScenario, i%2, "", number(wanted(run)), "(func() int)(nil)", want)
		}
		for _, c := range choices {
			for _, at := range [][2]int{{1, 0}, {1, 1}, {2, 0}, {2, 2}} {
				for _, inside := range []bool{false, true} {
					add("choice", choiceScenario, at[0], at[1], "", c, want, inside)
				}
			}
		}
	}
	for _, c := range comparisons {
		for _, turn := range []int{1, 3} {
			add("compare", strings.ReplaceAll(compareScenario, "\t%s\n\t_", "\t"+c[0]+"\n\t_"), c[1], turn)
		}
	}
	for _, p := range tablePointers {
		for _, use := range tableUses {
			add("table", tableScenario, p[0], strings.ReplaceAll(use, "(P)", "("+p[1]+")"))
		}
	}
	return out
}

// TestLaneOrigins compares symmetry with the full search for programs that keep
// the index of a worker or a choice where no reference shows the lane, compare
// what setup left behind, or read all slots at once.
func TestLaneOrigins(t *testing.T) {
	for kind, programs := range originPrograms(0, 1) {
		t.Run(kind, func(t *testing.T) {
			programs[0] = originHelpers + programs[0]
			if n := testLaneSources(t, programs, schedtest.ModelConfig{}); n[1] > 0 {
				t.Errorf("%d programs pass the full search", n[1])
			}
		})
	}
}

// carriedOwn matches the slot of a worker as an argument.
var carriedOwn = regexp.MustCompile(`&slots\[id\],`)

// origin writes a program of one of these kinds, with the function, the number or
// the pointer in it passed through containers. It fails for one position.
func (r *carrier) origin(i int) string {
	r.setup, r.names = "", 0
	want, first := r.IntN(2), r.IntN(3)
	number := func(code string) string {
		for strings.Contains(code, "N") {
			code = strings.Replace(code, "N", "("+strings.ReplaceAll(r.through("int", "(int(id)-F)", 1), "N", "\x00")+")", 1)
		}
		return strings.ReplaceAll(strings.ReplaceAll(code, "\x00", "N"), "\x01", "WANT")
	}
	wanted := func(code string) string { return strings.ReplaceAll(code, "WANT", fmt.Sprint(want)) }
	setup := func(first string) string { return first + "; " + strings.TrimPrefix(r.setup, "; ") }
	c := hookCopies[r.IntN(len(hookCopies))]
	switch k := r.IntN(6); k {
	case 0, 1:
		read := r.through("func() int", number(c[1]), 1)
		before := number(c[0])
		if k == 0 {
			run := carriedValue.ReplaceAllLiteralString(wanted(hookRuns[0]), read)
			return fmt.Sprintf(hookScenario, i, first, setup(""), before+"; "+run, "(func() int)(nil)", want)
		}
		p := hookPlaces[r.IntN(len(hookPlaces))]
		return fmt.Sprintf(hookScenario, i, first, setup(p[0]), before+"; "+carriedValue.ReplaceAllLiteralString(p[1], read), p[2], want)
	case 2:
		run := number(strings.ReplaceAll(indexRuns[r.IntN(11)], "WANT", "\x01"))
		return fmt.Sprintf(hookScenario, i, first, setup(""), wanted(run), "(func() int)(nil)", want)
	case 3:
		pick := r.through("int", "int("+choices[r.IntN(len(choices))]+")", 1)
		return fmt.Sprintf(choiceScenario, i, first+1, r.IntN(2)*(first+1), setup(""), pick, want, r.IntN(2) == 0)
	case 4:
		c := comparisons[r.IntN(len(comparisons))]
		own := r.through("*place", "&slots[id]", 1)
		return fmt.Sprintf(compareScenario, i, setup(strings.ReplaceAll(c[0], "%%", "%")), carriedOwn.ReplaceAllLiteralString(c[1], own+","), 1+2*r.IntN(2))
	}
	p := tablePointers[r.IntN(len(tablePointers))]
	table := r.through("*table", "("+p[1]+")", 1)
	return fmt.Sprintf(tableScenario, i, setup(p[0]), strings.ReplaceAll(tableUses[r.IntN(len(tableUses))], "(P)", "("+table+")"))
}

// TestLaneOriginsCarried passes the numbers and references in such programs
// through containers, calls and instructions.
func TestLaneOriginsCarried(t *testing.T) {
	r := &carrier{Rand: rand.New(rand.NewPCG(5, 6))}
	var programs []string
	for i := range 300 {
		programs = append(programs, r.origin(i))
	}
	programs[0] = originHelpers + programs[0]
	if n := testLaneSources(t, programs, schedtest.ModelConfig{}); n[0] < 250 {
		t.Errorf("%d programs fail", n[0])
	}
}

// TestLaneOriginsFair checks that symmetry still reduces such programs if they
// treat all slots alike.
func TestLaneOriginsFair(t *testing.T) {
	programs := originPrograms(2)
	for kind, floor := range map[string]int{"hook": 160, "run": 14, "index": 9, "choice": 45} {
		t.Run(kind, func(t *testing.T) {
			list := programs[kind]
			list[0] = originHelpers + list[0]
			if n := testLaneSources(t, list, schedtest.ModelConfig{}); n[0] > 0 || n[2] < floor {
				t.Errorf("%d programs fail, and symmetry reduces %d of %d", n[0], n[2], n[1])
			}
		})
	}
}
