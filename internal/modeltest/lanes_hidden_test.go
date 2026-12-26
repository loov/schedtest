package modeltest

import (
	"fmt"
	"testing"

	"github.com/loov/schedtest"
)

// The workers in this file get a pointer to their own index in a way that the
// scan does not follow, so a load through it gives a number of unknown origin.

const hiddenHelpers = `
type num2 num
type numbered struct{ id num }
type entry struct {
	n     int
	id    *num
	ref   *numbered
	array *[2]num
	list  []num
}

var (
	entries []entry
	started int
)

func (p *num) run(a *schedtest.Actor, last func(e *entry) bool) {
	started++
	order := started
	e := &entries[int(*p)]
	e.n++
	a.Step("pause")
	if last(e) && order == 1 {
		panic("asymmetric")
	}
}
func deref[T any](p *T) T { return *p }
`

// hiddenProgram fails only if the last worker was first. P is a pointer to the
// index of the worker with another type.
const hiddenProgram = `
func s%d(s *schedtest.Scenario) {
	var mu sync.Mutex
	slots, own := make([]int, 3), make([]*num, 3)
	hidden, done := map[int]*num{}, 0
	for id := range worker(3) {
		own[id] = (*num)(&id)
		hidden[int(id)] = (*num)(&id)
		sent := make(chan *num, 1)
		sent <- (*num)(&id)
		s.Go("worker", func(a *schedtest.Actor) {
			p := %s
			mu.Lock()
			done++
			order := done
			slots[id]++
			mu.Unlock()
			a.Step("pause")
			if %s && order == 1 {
				panic("asymmetric")
			}
		})
		_ = sent
	}
	_ = hidden
	schedtest.Lanes(s, 0, slots)
	schedtest.Lanes(s, 0, own)
}
`

// hiddenMethod starts the workers with a method of their number, which lies in a
// larger variable. LAST tells from the entry of a worker if it is the last one.
const hiddenMethod = `
func (p *num) run%[1]d(a *schedtest.Actor) { p.run(a, func(e *entry) bool { %[2]s }) }

func s%[1]d(s *schedtest.Scenario) {
	entries, started = make([]entry, 3), 0
	for i := range 3 {
		x := %[3]s
		entries[i] = %[4]s
		s.Go("worker", entries[i].id.run%[1]d)
	}
	schedtest.Lanes(s, 0, entries)
}
`

// hiddenChange fails only if two certain workers ran, since an actor gives one of
// them the index of the other.
const hiddenChange = `
func s%d(s *schedtest.Scenario) {
	slots, count := make([]int, 3), 0
	hidden := map[int]*worker{}
	ptrs := map[int]*num{}
	for id := range worker(3) {
		hidden[int(id)] = &id
		ptrs[int(id)] = (*num)(&id)
		s.Go("worker", func(a *schedtest.Actor) { a.Step("start"); slots[id]++; count++ })
	}
	s.Go("other", func(a *schedtest.Actor) {
		%s
		a.Step("pause")
		if slots[2] == 2 && count == 2 {
			panic("asymmetric")
		}
	})
	_ = ptrs
	schedtest.Lanes(s, 0, slots)
}
`

// TestLaneHiddenIndex reads and changes the index of a worker through pointers
// with another type.
func TestLaneHiddenIndex(t *testing.T) {
	var programs []string
	for _, ptr := range []string{"own[id]", "<-sent"} {
		for _, use := range []string{"*p == 2", "*(*num2)(p) == 2", "*(*int)(p) == 2", "*(*worker)(p) == 2", "deref(p) == 2", "func() num { return *p }() == 2"} {
			programs = append(programs, fmt.Sprintf(hiddenProgram, len(programs), ptr, use))
		}
	}
	for _, last := range []string{"return e.ref.id == 2", "x := *e.ref; return x.id == 2", "return *e.ref == numbered{2}", "return *(*num)(&e.ref.id) == 2"} {
		programs = append(programs, fmt.Sprintf(hiddenMethod, len(programs), last, "&numbered{num(i)}", "entry{id: &x.id, ref: x}"))
	}
	for _, last := range []string{
		"return e.array[1] == 2", "x := *e.array; return x[1] == 2", "return *e.array == [2]num{7, 2}", "x := [2]num{}; copy(x[:], e.list); return x[1] == 2", "return append([]num{}, e.list...)[1] == 2",
		"return slices.Contains(e.list, 2)", "for _, v := range e.list { if v == 2 { return true } }; return false", "for _, v := range e.array { if v == 2 { return true } }; return false", "return slices.Clone(e.list)[1] == 2",
	} {
		programs = append(programs, fmt.Sprintf(hiddenMethod, len(programs), last, "&[2]num{7, num(i)}", "entry{id: &x[1], array: x, list: x[:]}"))
	}
	for _, change := range []string{"*hidden[0] = 2", "*ptrs[0] = 2", "*(*num2)(ptrs[0]) = 2", "for _, p := range ptrs { if *p == 0 { *p = 2 } }", "func(p *num) { *p = 2 }(ptrs[0])"} {
		programs = append(programs, fmt.Sprintf(hiddenChange, len(programs), change))
	}
	programs[0] = hiddenHelpers + programs[0]
	if n := testLaneSources(t, programs, schedtest.ModelConfig{}); n[1] > 0 || n[3] > 0 {
		t.Errorf("%d programs pass the full search, and the scan accepts %d", n[1], n[3])
	}
}
