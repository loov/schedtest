package modeltest

import (
	"fmt"
	"maps"
	"slices"
	"testing"

	"github.com/loov/schedtest"
)

// The programs in this file loop over the slots up to a bound that setup fixed
// and that an actor lowers. The loop then leaves out the last slot, so it
// depends on the order of the lanes.

const boundHelpers = `
type inner struct{ pad, n int64 }
type inner2 inner
type limits struct {
	pad  int64
	in   inner
	list [2]int64
	e    *lowered
	k    code
}
type limits2 limits
type num64 int64
type lowered struct{ n int64 }
type code int64
type lowering interface{ lower() }
type hooked struct{ p *int64 }
type pointerHook hooked
type rings struct{ words []int64 }

func (*lowered) Error() string  { return "" }
func (code) Error() string      { return "" }
func (l *limits) lower()        { l.in.n = 0 }
func (h hooked) Error() string  { *h.p = 0; return "" }
func (h hooked) As(any) bool    { *h.p = 0; return false }
func (h hooked) Is(error) bool  { *h.p = 0; return false }
func (h hooked) Unwrap() error  { *h.p = 0; return nil }
func (h *pointerHook) Error() string { *h.p = 0; return "" }
func set(p *int64)              { *p = 0 }
func put[T any](p *T, v T)      { *p = v }
func fill[T any](x []T, v T)    { x[1] = v }
`

// boundProgram gives a bound of 2 + LOAD, which is 3 after setup. The reader runs
// WRITE before the loop.
const boundProgram = `
func s%d(s *schedtest.Scenario) {
	c := limits{1, inner{1, 1}, [2]int64{1, 1}, &lowered{1}, 1}
	m, np, lp, ap, cp := map[int]*limits{0: &c}, &c.in.n, &c.list[1], &c.list, &c
	mp, words, zero := map[int]*int64{0: &c.in.n}, c.list[:], []int64{0, 0}
	slots, count := make([]int, 3), 0
	for id := range worker(3) {
		s.Go("worker", func(a *schedtest.Actor) { slots[id] = 1; count++ })
	}
	s.Go("reader", func(a *schedtest.Actor) {
		%s
		a.Step("read")
		n := 0
		for i := %s(0); i < 2+%s; i++ {
			n += slots[i]
		}
		if n == 0 && count > 0 {
			panic("asymmetric")
		}
	})
	_, _, _, _, _, _, _, _ = m, np, lp, ap, cp, mp, words, zero
	s.Lanes(0, slots)
}
`

// boundWrites lists code that sets the bound to zero, by the variable that holds
// it.
var boundWrites = map[string][]string{
	"field": {
		"c.in.n = 0",
		"*np = 0",
		"*m[0] = limits{}",
		"m[0].in = inner{}",
		"m[0].in.n = 0",
		"*mp[0] = 0",
		"*(*limits2)(m[0]) = limits2{}",
		"(*limits2)(m[0]).in.n = 0",
		"(*inner2)(&m[0].in).n = 0",
		"*(*inner2)(&m[0].in) = inner2{}",
		"*(*num64)(mp[0]) = 0",
		"set(mp[0])",
		"put(mp[0], 0)",
		"put(m[0], limits{})",
		"func() { m[0].in.n = 0 }()",
		"func() { defer set(mp[0]) }()",
		"for _, p := range mp { *p = 0 }",
		"m[0].lower()",
		"(*limits).lower(m[0])",
		"f := m[0].lower; f()",
		"lowering(m[0]).lower()",
		"done := make(chan bool); go func() { *mp[0] = 0; close(done) }(); <-done",
		"var once sync.Once; once.Do(func() { *mp[0] = 0 })",
		"q := make(chan *int64, 1); q <- mp[0]; *<-q = 0",
		"x := hooked{mp[0]}; *x.p = 0",
		"_ = fmt.Sprintln(&hooked{mp[0]})",
		"_ = fmt.Sprintf(\"%v\", &hooked{mp[0]})",
		"_ = fmt.Errorf(\"%w\", hooked{mp[0]})",
		"_ = fmt.Errorf(\"%w\", &pointerHook{mp[0]})",
		"_ = errors.Is(hooked{mp[0]}, errors.New(\"\"))",
		"_ = errors.As(hooked{mp[0]}, new(*lowered))",
		"_ = errors.Unwrap(hooked{mp[0]})",
		"atomic.AddInt64(&c.in.n, -1)",
		"atomic.AddInt64(mp[0], -1)",
		"atomic.StoreInt64(&c.in.n, 0)",
		"atomic.StoreInt64(mp[0], 0)",
		"atomic.SwapInt64(&c.in.n, 0)",
		"atomic.SwapInt64(mp[0], 0)",
		"atomic.CompareAndSwapInt64(&c.in.n, 1, 0)",
		"atomic.CompareAndSwapInt64(mp[0], 1, 0)",
		"atomic.AndInt64(&c.in.n, 0)",
		"atomic.AndInt64(mp[0], 0)",
		"func() { defer atomic.StoreInt64(mp[0], 0) }()",
	},
	"element": {
		"c.list[1] = 0",
		"words[1] = 0",
		"*lp = 0",
		"*m[0] = limits{}",
		"m[0].list = [2]int64{}",
		"m[0].list[1] = 0",
		"m[0].list[:][1] = 0",
		"for i := range m[0].list { m[0].list[i] = 0 }",
		"*ap = [2]int64{}",
		"x := rings{m[0].list[:]}; x.words[1] = 0",
		"put(&m[0].list, [2]int64{})",
		"fill(m[0].list[:], 0)",
		"set(&m[0].list[1])",
		"atomic.StoreInt64(&m[0].list[1], 0)",
		"copy(words, zero)",
		"copy(c.list[1:], zero)",
		"copy(m[0].list[:], zero)",
		"clear(words)",
		"clear(c.list[1:])",
		"clear(m[0].list[:])",
		"_ = append(words[:1], 0)",
		"_ = append(c.list[:0], zero...)",
		"_ = append(m[0].list[:1], 0)",
		"x := words[:1]; x = append(x, 0); _ = x",
		"x := append(m[0].list[:0], 0); x = append(x, 0); _ = x",
		"_ = append(slices.Grow(words[:1], 1), 0)",
	},
	"error": {
		"c.e = &lowered{}",
		"*c.e = lowered{}",
		"m[0].e.n = 0",
		"_ = errors.As(&lowered{}, &c.e)",
		"_ = errors.As(fmt.Errorf(\"%w\", &lowered{}), &m[0].e)",
		"var target any = &m[0].e; _ = errors.As(&lowered{}, target)",
		"func(target any) { errors.As(&lowered{}, target) }(&c.e)",
		"targets := map[int]any{0: &c.e}; errors.As(&lowered{}, targets[0])",
	},
	"code": {
		"_ = errors.As(code(0), &c.k)",
		"_ = errors.As(code(0), &m[0].k)",
	},
}

// boundCopy reads all fields to get one of them.
const boundCopy = "func() *lowered { x := c; return x.e }().n"

// boundLoads lists the types of the bound and code that reads it. The first one
// reads the variable directly.
var boundLoads = map[string][][2]string{
	"field":   {{"int64", "c.in.n"}, {"int64", "*np"}, {"int64", "cp.in.n"}, {"int64", "(*limits2)(cp).in.n"}, {"num64", "*(*num64)(np)"}, {"int64", "(*inner2)(&c.in).n"}},
	"element": {{"int64", "c.list[1]"}, {"int64", "*lp"}, {"int64", "words[1]"}, {"int64", "ap[1]"}, {"int64", "cp.list[1]"}},
	"error":   {{"int64", "c.e.n"}, {"int64", "cp.e.n"}, {"int64", boundCopy}},
	"code":    {{"code", "c.k"}, {"code", "cp.k"}},
}

// boundFair lists code that leaves every bound alone.
var boundFair = []string{
	"",
	"m[0].pad = 0",
	"m[0].in.pad = 0",
	"m[0].list[0] = 0",
	"atomic.AddInt64(&c.pad, 1)",
	"atomic.LoadInt64(mp[0])",
	"x := rings{}; x.words = append(x.words, 1)",
	"_ = append(words, 0)",
	"_ = append(words[:1:1], 0)",
	"_ = slices.Clone(m[0].list[:])",
	"copy(zero, words)",
	"clear(map[int]int{1: 1})",
	"_ = fmt.Sprint(c.in.n, mp[0] == nil)",
	"_ = errors.Is(&lowered{}, c.e)",
	"var e *lowered; _ = errors.As(&lowered{}, &e)",
	"var p atomic.Pointer[limits]; p.Store(m[0])",
	"ctx := context.WithValue(context.Background(), 1, m[0]); _ = ctx",
}

// TestLaneBoundWrites lowers a bound in every way and reads it in every way. A
// scan that misses the write lets symmetry merge states that the loop tells
// apart.
func TestLaneBoundWrites(t *testing.T) {
	var programs []string
	for _, kind := range slices.Sorted(maps.Keys(boundWrites)) {
		for _, write := range boundWrites[kind] {
			for _, load := range boundLoads[kind] {
				programs = append(programs, fmt.Sprintf(boundProgram, len(programs), write, load[0], load[1]))
			}
		}
	}
	programs[0] = boundHelpers + programs[0]
	if n := testLaneSources(t, programs, schedtest.ModelConfig{}); n[1] > 0 || n[3] > 0 {
		t.Errorf("%d programs pass the full search, and the scan accepts %d", n[1], n[3])
	}
}

// TestLaneBoundFair checks that writes to other variables keep the reduction.
func TestLaneBoundFair(t *testing.T) {
	var programs []string
	for _, write := range boundFair {
		for _, kind := range slices.Sorted(maps.Keys(boundLoads)) {
			for _, load := range boundLoads[kind] {
				// The scan does not tell the elements of an array apart, and a
				// copy of a struct with a changed field counts as changed.
				if write == "" || kind != "element" && load[1] != boundCopy {
					programs = append(programs, fmt.Sprintf(boundProgram, len(programs), write, load[0], load[1]))
				}
			}
		}
	}
	programs[0] = boundHelpers + programs[0]
	if n := testLaneSources(t, programs, schedtest.ModelConfig{}); n[2] != len(programs) {
		t.Errorf("symmetry reduces %d of %d programs", n[2], len(programs))
	}
}
