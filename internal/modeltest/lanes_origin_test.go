package modeltest

import (
	"fmt"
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
func originPrograms() map[string][]string {
	out := map[string][]string{}
	add := func(kind, format string, args ...any) {
		out[kind] = append(out[kind], fmt.Sprintf(format, append([]any{len(out[kind])}, args...)...))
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
	for kind, programs := range originPrograms() {
		t.Run(kind, func(t *testing.T) {
			programs[0] = originHelpers + programs[0]
			if n := testLaneSources(t, programs, schedtest.ModelConfig{}); n[1] > 0 {
				t.Errorf("%d programs pass the full search", n[1])
			}
		})
	}
}
