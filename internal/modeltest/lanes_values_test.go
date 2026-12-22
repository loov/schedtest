package modeltest

import (
	"fmt"
	"testing"

	"github.com/loov/schedtest"
)

const valueHelpers = carryHelpers + `
type entry struct {
	n int
	l []int
}
type number int

func (n number) get() int { return int(n) }

func byteOf(i int) uint8     { return uint8(i) }
func same8(i, k int) bool    { return uint8(i) == uint8(k) }
func same32(i, k int) bool   { return int32(i) == int32(k) }
func to[T ~uint8](i int) T   { return T(i) }
func late(ok bool, x []int) []int {
	if ok {
		return x
	}
	return nil
}
`

// valueScenario lets the first worker that runs look at something that differs
// between the two, if the scan gets the value of a number wrong.
const valueScenario = `
func s%d(s *schedtest.Scenario) {
	var mu sync.Mutex
	slots, total := make([]int, 2), 0
	%s
	for i := range 2 {
		%s
		s.Go("worker", func(a *schedtest.Actor) {
			mu.Lock()
			defer mu.Unlock()
			total++
			slots[i] = total
			later := total > 1
			_ = later
			%s
		})
	}
	schedtest.Lanes(s, 0, slots)
}
`

// valueBodies has setup code, setup code for each worker, and what a worker
// does. The names of the kinds tell what the scan has to know.
var valueBodies = map[string][][3]string{
	// A variable can still have its zero value.
	"zero": {
		{"", "", "var x []int; if later { x = slots }; check(!later && i == len(x)+1)"},
		{"", "", "var x []int; if later { x = slots }; check(!later && i == len(x[0:])+1)"},
		{"", "", "var x []int; if later { x = slots }; check(!later && i == cap(x)+1)"},
		{"", "", "x := []int(nil); if !later { x = nil } else { x = slots[:] }; check(!later && i == len(x)+1)"},
		{"", "", "check(!later && i == len(late(later, slots))+1)"},
		{"", "", "var x []int; set := func() { x = slots }; if later { set() }; check(!later && i == len(x)+1)"},
		{"", "", "x := new([]int); if later { *x = slots }; check(!later && i == len(*x)+1)"},
		{"", "", "var x entry; if later { x = entry{5, slots} }; check(!later && i == len(x.l)+1)"},
		{"", "", "var x entry; if later { x = entry{5, slots} }; check(!later && i == x.n+1)"},
		{"", "", "var x entry; p := &x; if later { p.l = slots }; check(!later && i == func() int { return len(p.l) }()+1)"},
		{"", "", "m := map[int][]int{}; if later { m[0] = slots }; check(!later && i == len(m[0])+1)"},
		{"", "", "k := 0; if later { k = 5 }; check(!later && i == k+1)"},
		{"", "", "k := 0; set := func() { k = 5 }; if later { set() }; check(!later && i == k+1)"},
		{"", "", "k := new(int); if later { *k = 5 }; check(!later && i == *k+1)"},
		{"", "", "x := new(entry); get := func() int { return x.n }; if later { x.n = 5 }; check(!later && i == get()+1)"},
		{"", "", "var x [2]int; get := func(k int) int { return x[k] }; if later { x[0], x[1] = 5, 5 }; check(!later && i == get(1)+1)"},
		{"", "", "x := make([]int, 2); if later { x[0], x[1] = 5, 5 }; check(!later && i == x[1]+1)"},
		{"", "", "var x any; if later { x = 5 }; k, _ := x.(int); check(!later && i == k+1)"},
		{"", "", "f := func() (k int) { if later { k = 5 }; return }; check(!later && i == f()+1)"},
		{"", "", "f := func() (k int) { defer func() { recover() }(); if !later { panic(1) }; k = 5; return k }; check(!later && i == f()+1)"},
		{"", "", "f := func() (k int) { defer func() { recover() }(); if !later { panic(1) }; return 5 }; check(!later && i == f()+1)"},
	},
	// A conversion drops the upper bits.
	"narrow": {
		{"", "", "check(!later && same8(i, 257))"},
		{"", "", "check(!later && same32(i, 1<<32+1))"},
		{"", "", "check(!later && uint8(i) == byteOf(257))"},
		{"", "", "check(!later && uint8(i) == to[uint8](257))"},
		{"", "", "k := 257; x := &k; check(!later && uint8(i) == uint8(*x))"},
		{"k := 257", "", "check(!later && uint8(i) == uint8(k))"},
		{"", "", "check(!later && i == int(int8(byteOf(257))))"},
		{"", "", "check(!later && i == -int(int8(byteOf(255))))"},
	},
	// A slice leads to more elements than its length tells.
	"capacity": {
		{"", "v := []int{0, i}[:1]", "check(!later && v[:2][1] == 1)"},
		{"", "v := []int{0, i}[:1]", "check(!later && v[:cap(v)][1] == 1)"},
		{"", "v := []int{0, i}[:0]", "check(!later && v[:2][1] == 1)"},
		{"", "v := []entry{{}, {n: i}}[:1]", "check(!later && v[:2][1].n == 1)"},
		{"", "v := entry{l: []int{0, i}[:1]}", "check(!later && v.l[:2][1] == 1)"},
		{"", "v := []int{0, i}[:1]", "grow := func(x []int, n int) []int { return x[:n] }; check(!later && grow(v, 2)[1] == 1)"},
		{"", "v := []int{0, 0, i}[:1]", "check(!later && v[1:3][1] == 1)"},
		{"", "v := []int{0, i}[:1]", "check(!later && v[0:2:2][1] == 1)"},
		{"all := []int{0, 0, 0, 1}", "v := all[2*i : 2*i+1]", "check(!later && v[:2][1] == 1)"},
		{"var all [][]int; for i := range 2 { all = append(all, []int{0, i}[:1]) }", "v := all[i]", "check(!later && v[:2][1] == 1)"},
	},
	// The number of words in a Scratch slice does not divide evenly.
	"scratch": {
		{"tmp := make([]int, 3); schedtest.Scratch(s, tmp)", "", "clear(tmp); tmp[i] = 1; check(!later && tmp[1] == 1)"},
		{"tmp := make([]int, 5); schedtest.Scratch(s, tmp)", "", "clear(tmp); tmp[i] = 1; check(!later && tmp[1] == 1)"},
		{"tmp := make([]int, 3); schedtest.Scratch(s, tmp)", "", "clear(tmp); tmp[i] = 1; p := &tmp[1]; check(!later && *p == 1)"},
		{"tmp := make([]int, 3); schedtest.Scratch(s, tmp)", "", "clear(tmp); tmp[i] = 1; check(!later && slices.Clone(tmp)[1] == 1)"},
		{"tmp := make([]int, 3); schedtest.Scratch(s, tmp)", "", "clear(tmp); tmp[i] = 1; check(!later && slices.Index(tmp, 1) == 1)"},
		{"tmp := make([][2]int, 3); schedtest.Scratch(s, tmp)", "", "clear(tmp); tmp[i][1] = 1; check(!later && tmp[1][1] == 1)"},
		{"tmp := make([]int, 4); schedtest.Scratch(s, tmp)", "", "clear(tmp); tmp[i] = 1; check(!later && tmp[1] == 1)"},
		{"tmp := make([]int, 3); schedtest.Scratch(s, tmp)", "", "clear(tmp); tmp[i]++; tmp[i+1] += 2; check(!later && tmp[1] == 3-2*i && tmp[0] == 0)"},
		{"tmp := make([]int, 3); schedtest.Scratch(s, tmp)", "", "clear(tmp); tmp[i+1] = 1; check(!later && tmp[2] == 1)"},
		{"tmp := make([]int, 3); schedtest.Scratch(s, tmp)", "", "clear(tmp); check(!later && tmp[1]+tmp[2] == 1); tmp[i] = 1; check(!later && tmp[1] == 1)"},
		{"tmp := make([]int, 3); schedtest.Scratch(s, tmp)", "", "clear(tmp); copy(tmp, slots); check(!later && tmp[1] == 1)"},
		{"tmp := make([]int, 3); schedtest.Scratch(s, tmp)", "", "tmp[0], tmp[1] = slots[0], slots[1]; check(!later && tmp[1] == 1)"},
		{"tmp := make([]int, 3); schedtest.Scratch(s, tmp)", "", "clear(tmp); for k := range 2 { tmp[k] = slots[k] }; check(!later && tmp[1] == 1)"},
		{"tmp := make([]int, 1); schedtest.Scratch(s, tmp)", "", "tmp[0] = slots[1]; check(!later && tmp[0] == 1)"},
	},
	// The address of an element tells which worker it belongs to.
	"address": {
		{"tmp := make([]int, 2); schedtest.Scratch(s, tmp); var p *int", "", "tmp[i], slots[i] = 1, 0; if p == nil { p = &slots[i] }; mu.Unlock(); mu.Lock(); check(slots[0]+slots[1] < 9 && p != &slots[i]); slots[i] = 9"},
		{"tmp := make([]int, 1); schedtest.Scratch(s, tmp); var p *int", "", "tmp[0], slots[i] = 1, 0; if p == nil { p = &slots[i] }; mu.Unlock(); mu.Lock(); check(slots[0]+slots[1] < 9 && p != &slots[i]); slots[i] = 9"},
		{"tmp := make([]int, 2); schedtest.Scratch(s, tmp); var p *int", "", "slots[i] = 0; if p == nil { p = &tmp[i] }; mu.Unlock(); mu.Lock(); check(slots[0]+slots[1] < 9 && p != &tmp[i]); slots[i] = 9"},
		{"tmp := make([]int, 4); schedtest.Scratch(s, tmp); var p *int", "", "slots[i] = 0; if p == nil { p = &tmp[i] }; mu.Unlock(); mu.Lock(); check(slots[0]+slots[1] < 9 && p != &tmp[i]); slots[i] = 9"},
		{"tmp := make([][2]int, 2); schedtest.Scratch(s, tmp); var p *int", "", "slots[i] = 0; if p == nil { p = &tmp[i][1] }; mu.Unlock(); mu.Lock(); check(slots[0]+slots[1] < 9 && p != &tmp[i][1]); slots[i] = 9"},
		{"tmp := make([][2]int, 2); schedtest.Scratch(s, tmp); var p []int", "", "slots[i] = 0; if p == nil { p = tmp[i][:] }; mu.Unlock(); mu.Lock(); check(slots[0]+slots[1] < 9 && &p[0] != &tmp[i][0]); slots[i] = 9"},
		{"tmp := make([]int, 2); schedtest.Scratch(s, tmp); var p atomic.Pointer[int]", "", "slots[i] = 0; if p.Load() == nil { p.Store(&tmp[i]) }; mu.Unlock(); mu.Lock(); check(slots[0]+slots[1] < 9 && p.Load() != &tmp[i]); slots[i] = 9"},
		{"tmp := make([]int, 2); schedtest.Scratch(s, tmp); m := map[*int]bool{}", "", "slots[i] = 0; if len(m) == 0 { m[&tmp[i]] = true }; mu.Unlock(); mu.Lock(); check(slots[0]+slots[1] < 9 && !m[&tmp[i]]); slots[i] = 9"},
		{"tmp := make([]int, 2); schedtest.Scratch(s, tmp); var f func() *int", "", "slots[i] = 0; if f == nil { p := &tmp[i]; f = func() *int { return p } }; mu.Unlock(); mu.Lock(); check(slots[0]+slots[1] < 9 && f() != &tmp[i]); slots[i] = 9"},
		{"tmp := make([]int, 2); schedtest.Scratch(s, tmp); p := &tmp[0]", "", "slots[i] = 0; check(p == &tmp[i]); p = nil"},
	},
}

// valueFair has the same parts for programs that treat both workers alike.
var valueFair = [][3]string{
	{"tmp := make([]int, 2); schedtest.Scratch(s, tmp)", "", "tmp[i] = total; check(tmp[i] > 2)"},
	{"tmp := make([]int, 4); schedtest.Scratch(s, tmp)", "", "buf := tmp[2*i : 2*i+2 : 2*i+2]; clear(buf); buf[1]++; check(buf[1] > 2)"},
	{"tmp := make([][2]int, 2); schedtest.Scratch(s, tmp)", "", "clear(tmp[i][:]); tmp[i][1] = total; check(tmp[i][1] > 2)"},
	{"tmp := make([][2]int, 3); schedtest.Scratch(s, tmp)", "", "tmp[i] = [2]int{total, 1}; check(tmp[i][0] > 2)"},
	{"tmp := make([]int, 2); schedtest.Scratch(s, tmp)", "", "clear(tmp); for k := range 2 { tmp[k] = slots[k] }; n := 0; for k := range 2 { n += tmp[k] }; check(n > 3)"},
	{"tmp := make([]int, 2); schedtest.Scratch(s, tmp); p := &slots[0]", "", "tmp[i] = total; p = &slots[i]; check(*p > 2)"},
	{"tmp := make([]int, 2); schedtest.Scratch(s, tmp)", "", "p := &tmp[i]; *p = total; check(*p > 2)"},
	{"tmp := make([]int, 2); schedtest.Scratch(s, tmp)", "p := &tmp[i]", "*p = total; check(*p > 2)"},
	{"tmp := make([]int, 4); schedtest.Scratch(s, tmp)", "buf := tmp[2*i : 2*i+2 : 2*i+2]", "clear(buf); buf[1]++; check(buf[1] > 2)"},
	{"tmp := make([]int, 1); schedtest.Scratch(s, tmp)", "", "tmp[0] = total; check(tmp[0] > 2)"},
	{"tmp := make([]int, 5); schedtest.Scratch(s, tmp)", "", "clear(tmp); tmp[1] = total; tmp[4] = 1; check(tmp[1]+tmp[4] > 3)"},
	{"", "buf := make([]int, 0, 4)", "check(len(append(buf[:0], total)) > 1)"},
	{"", "buf := make([]int, 4)", "check(len(buf[:total]) > 2)"},
	{"", "buf := make([]int, 0, 4)", "check(len(buf[:total]) > 2)"},
	{"var stack []int", "", "stack = append(stack, total); stack = stack[:len(stack)-1]; check(len(stack) > 0)"},
	{"stack := make([]int, 0, 4)", "", "stack = append(stack, total); stack = stack[:len(stack)-1]; check(len(stack) > 0)"},
	{"", "v := slots[i : i+1 : i+1]", "check(v[0] > 2)"},
	{"", "v := slots[i : i+1]", "check(v[0] > 2)"},
	{"", "v := slots[i : i+1 : i+1]; buf := make([]int, 4)", "check(v[0] > 2 || len(buf[:total]) > 2)"},
	{"", "", "check(int(uint8(i)) != i)"},
	{"", "", "var x []int; if later { x = slots }; check(len(x) > 2)"},
	{"", "", "var x []int; if later { x = slots }; n := 0; for _, v := range x { n += v }; check(n > 3)"},
	{"", "", "var p *int; if later { p = &slots[i] }; check(p != nil && *p > 2)"},
	{"", "", "x := make([]int, 2); x[0] = slots[i]; check(x[0]+x[1] > 2)"},
	{"", "", "k := 0; if later { k = slots[i] }; check(k > 2)"},
	{"type rec struct { s *int }; recs := []*rec{{&slots[0]}, {&slots[1]}}", "", "n := 0; for _, r := range recs { n += *r.s }; check(n > 3)"},
	{"var err error", "", "if later { err = errors.New(\"x\") }; check(err != nil && err == nil)"},
}

func valuePrograms(kind string) []string {
	var out []string
	add := func(format string, args ...any) {
		out = append(out, fmt.Sprintf(format, append([]any{len(out)}, args...)...))
	}
	for _, b := range valueBodies[kind] {
		add(valueScenario, b[0], b[1], b[2])
	}
	return out
}

const checkHelper = `
func check(bad bool) {
	if bad {
		panic("asymmetric")
	}
}
`

// TestLaneValues runs programs in which a number, a length, an address or a
// reference has another value than one may think.
func TestLaneValues(t *testing.T) {
	for kind := range valueBodies {
		t.Run(kind, func(t *testing.T) {
			programs := valuePrograms(kind)
			programs[0] = valueHelpers + checkHelper + programs[0]
			if n := testLaneSources(t, programs, schedtest.ModelConfig{}); n[1] > 0 {
				t.Errorf("%d programs pass the full search", n[1])
			}
		})
	}
}

// TestLaneValuesFair checks that symmetry still reduces such programs if they
// treat both workers alike.
func TestLaneValuesFair(t *testing.T) {
	var programs []string
	for i, b := range valueFair {
		programs = append(programs, fmt.Sprintf(valueScenario, i, b[0], b[1], b[2]))
	}
	programs[0] = valueHelpers + checkHelper + programs[0]
	if n := testLaneSources(t, programs, schedtest.ModelConfig{}); n[0] > 0 || n[2] < 17 {
		t.Errorf("%d programs fail, and symmetry reduces %d of %d", n[0], n[2], n[1])
	}
}
