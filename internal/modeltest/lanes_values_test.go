package modeltest

import (
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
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
func same32(i int, k int64) bool { return int32(i) == int32(k) }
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

// panicScenario lets a reader run code that panics for one of two numbers.
const panicScenario = `
func s%d(s *schedtest.Scenario) {
	var mu sync.Mutex
	slots, total := make([]int, 2), 0
	%s
	for i := range 2 {
		s.Go("worker", func(a *schedtest.Actor) {
			mu.Lock()
			total++
			slots[i] = 3 - 2*total
			mu.Unlock()
		})
	}
	s.Go("reader", func(a *schedtest.Actor) {
		mu.Lock()
		defer mu.Unlock()
		%s
	})
	schedtest.Lanes(s, 0, slots)
}
`

// valueBodies has setup code, setup code for each worker, and what a worker
// does. The names of the kinds tell what the scan has to know.
var valueBodies = map[string][][3]string{
	// A variable can still have its zero value.
	"zero": {
		{"var empty []int", "", "x := empty; if later { x = slots }; check(!later && i == len(x)+1)"},
		{"var empty []int", "", "x := empty; if later { x = slots }; check(!later && i == cap(x)+1)"},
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

// panicking maps each text of a panic to code that raises it if the number X is
// -1, and not if it is 1.
var panicking = map[string][]string{
	"negative shift amount": {"_ = 1 << X", "_ = 1 >> X", "k := 1; k <<= X", "_ = uint8(1) << int8(X)"},
	"integer divide by zero": {"_ = 1 / (X + 1)", "_ = 1 % (X + 1)", "k := 8; k /= X + 1", "_, _ = bits.Div(0, 1, uint(X+1))", "_, _ = bits.Div64(0, 1, uint64(X+1))",
		"_ = bits.Rem(0, 1, uint(X+1))", "_ = bits.Rem32(0, 1, uint32(X+1))"},
	"integer overflow":                       {"_, _ = bits.Div(2, 0, uint(X+2))", "_, _ = bits.Div32(2, 0, uint32(X+2))"},
	"strings: negative Repeat count":         {`_ = strings.Repeat("x", X)`, `_ = len(strings.Repeat("", X))`},
	"strings: Repeat output length overflow": {`_ = strings.Repeat("abcd", 1+(1-X)<<61)`},
	"makechan: size out of range":            {"_ = make(chan int, X)", "_ = make(chan entry, X)"},
	"growslice: len out of range":            {"z := make([]struct{}, int(^uint(0)>>1) - (X+1)); _ = append(z, struct{}{})"},
	"makeslice: len out of range":            {"_ = make([]int, X)"},
	"makeslice: cap out of range":            {"_ = make([]int, 2, X+2)"},
	"index out of range":                     {"_ = []int{1, 2}[X]", "_ = [2]int{1, 2}[X]", `_ = "ab"[X]`, "l := make([]int, 2); l[X]++", "l := [2]int{}; _ = &l[X]"},
	"slice bounds out of range":              {"_ = []int{1, 2}[X:]", "_ = []int{1, 2}[:X]", `_ = "ab"[X:]`, "_ = make([]int, 2)[0:1:X]"},
	"nil pointer dereference": {"var p *entry; if X > 0 { p = new(entry) }; _ = p.n", "var p *entry; if X > 0 { p = new(entry) }; _ = &p.n", "var p *int; if X > 0 { p = new(int) }; *p = 1",
		"var p *[2]int; if X > 0 { p = new([2]int) }; _ = p[:]", "var f func(); if X > 0 { f = func() {} }; f()", "var e error; if X > 0 { e = errors.New(\"x\") }; _ = e.Error()",
		"var e error; if X > 0 { e = errors.New(\"x\") }; _ = e.Error", "var m *sync.Mutex; if X > 0 { m = new(sync.Mutex) }; _ = m.TryLock()"},
	"called using nil *":                              {"var p *number; if X > 0 { p = new(number) }; var g interface{ get() int } = p; _ = g.get()"},
	"strconv: illegal AppendInt/FormatInt base":       {"_ = strconv.FormatUint(1, X+2)", "_ = strconv.FormatUint(1, 36-X)"},
	"interface conversion":                            {"var e any = X; if X < 0 { e = \"x\" }; _ = e.(int)", "var e any; if X > 0 { e = 1 }; _ = e.(int)", "var e any = X; if X > 0 { e = number(1) }; _ = e.(interface{ get() int })"},
	"comparing uncomparable type":                     {"var e any = X; if X < 0 { e = []int{} }; _ = e == e", "var e any = X; if X < 0 { e = []int{} }; k := [1]any{e}; _ = k == k", "var e any = X; if X < 0 { e = []int{} }; _ = slices.Contains([]any{e}, e)"},
	"assignment to entry in nil map":                  {"var m map[int]int; if X > 0 { m = map[int]int{} }; m[0] = 1"},
	"hash of unhashable":                              {"var e any = X; if X < 0 { e = []int{} }; var m sync.Map; m.Store(e, 1)", "var e any = X; if X < 0 { e = []int{} }; var m sync.Map; m.Load(e)"},
	"close of nil channel":                            {"var c chan int; if X > 0 { c = make(chan int) }; close(c)"},
	"close of closed channel":                         {"c := make(chan int); if X < 0 { close(c) }; close(c)"},
	"send on closed channel":                          {"c := make(chan int, 1); if X < 0 { close(c) }; c <- 1"},
	"unsafe.Slice: len out of range":                  {"_ = unsafe.Slice(new(byte), X)"},
	"unsafe.Slice: ptr is nil and len":                {"var p *byte; _ = unsafe.Slice(p, 1-X)"},
	"compare and swap of inconsistently typed values": {"var e any = 1; if X < 0 { e = \"x\" }; var v atomic.Value; v.Store(1); v.CompareAndSwap(1, e)"},
	"sync/atomic: ":                                   {"var e any; if X > 0 { e = 1 }; var v atomic.Value; v.Store(e)", "var e any = 1; if X < 0 { e = \"x\" }; var v atomic.Value; v.Store(1); v.Store(e)"},
	"cannot create context from nil parent":           {"var c context.Context; if X > 0 { c = context.Background() }; _, stop := context.WithCancel(c); stop()", "var c context.Context; if X > 0 { c = context.Background() }; _ = context.WithValue(c, number(1), 2)"},
	"nil key":                                         {"var k any; if X > 0 { k = number(1) }; _ = context.WithValue(context.Background(), k, 2)"},
	"key is not comparable":                           {"var k any = number(1); if X < 0 { k = []int{} }; _ = context.WithValue(context.Background(), k, 2)"},
	"errors: target cannot be nil":                    {"var e any; if X > 0 { e = new(error) }; _ = errors.As(errors.New(\"x\"), e)"},
	"errors: target must be a non-nil pointer":        {"var e any = X; if X > 0 { e = new(error) }; _ = errors.As(errors.New(\"x\"), e)"},
	"errors: *target must be interface":               {"var e any = new(int); if X > 0 { e = new(error) }; _ = errors.As(errors.New(\"x\"), e)"},
	"non-positive interval for NewTicker":             {"c := time.NewTicker(time.Duration(X)); c.Stop()"},
	"non-positive interval for Ticker.Reset":          {"c := time.NewTicker(1); c.Reset(time.Duration(X)); c.Stop()"},
	"time: ":                                          {"c := new(time.Timer); if X > 0 { c = time.NewTimer(1) }; c.Stop()"},
	"sync.Cond is copied":                             {"var c [2]sync.Cond; if X < 0 { c[0].Broadcast() }; copy(c[1:], c[:1]); c[1].Broadcast()"},
	"sync: negative WaitGroup counter":                {"var g sync.WaitGroup; g.Add(X)"},
	"panic called with nil argument":                  {"if X < 0 { panic(nil) }"},
	"cannot be negative":                              {"_ = slices.Grow([]int{}, X)"},
}

// panicLoops run such code in the order of the slots, or for one of them.
var panicLoops = []string{
	"if total != 2 { return }; for _, n := range slots { CODE; if n > 0 { return } }",
	"if total != 2 { return }; for _, n := range slots { func(n int) { CODE }(n); if n > 0 { return } }",
	"if total != 2 { return }; sum := 0; for _, n := range slots { sum += n; k := 2*max(sum, -1)+1; k = max(k, -1); { n := min(k, 1); CODE } }",
	"if total != 1 { return }; n := 1 - 2*slots[1]; CODE",
	"if total != 1 { return }; k := slots[1]; n := 1 - 2*k; func() { CODE }()",
}

// harmless code cannot panic, and symmetry has to accept it.
var harmless = []string{"_ = 1 << 3", "_ = 1 << uint(X+1)", "_ = 8 / 2", "_ = make(chan int, 2)", `_ = strings.Contains("ab", "b")`, "_ = bits.Len(uint(X))", "_ = max(X, 3)", "_ = strconv.Itoa(X)"}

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

var numberX = regexp.MustCompile(`\bX\b`)

func panicPrograms(codes []string) []string {
	var out []string
	for _, code := range codes {
		for _, loop := range panicLoops {
			out = append(out, fmt.Sprintf(panicScenario, len(out), "", strings.ReplaceAll(loop, "CODE", "{ _ = n; "+numberX.ReplaceAllString(code, "n")+" }")))
		}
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

// TestLanePanics runs code that panics for the slot of one worker. It needs an
// entry for every panic of the model that a program can recover.
func TestLanePanics(t *testing.T) {
	files, err := filepath.Glob("../../model*.go")
	if err != nil {
		t.Fatal(err)
	}
	texts := 0
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range regexp.MustCompile(`(?:runtimeError|plainPanic|libraryPanic)\((?:fmt\.Sprintf\()?"([^"]+)"`).FindAllSubmatch(data, -1) {
			texts++
			if !slices.ContainsFunc(sortedNames(panicking), func(text string) bool { return len(panicking[text]) > 0 && strings.Contains(string(m[1]), text) }) {
				t.Errorf("%s: no program for the panic %q", file, m[1])
			}
		}
	}
	if texts < 10 {
		t.Errorf("found only %d texts", texts)
	}
	var codes []string
	for _, text := range sortedNames(panicking) {
		codes = append(codes, panicking[text]...)
	}
	programs := panicPrograms(codes)
	programs[0] = valueHelpers + programs[0]
	if n := testLaneSources(t, programs, schedtest.ModelConfig{}); n[1] > 0 {
		t.Errorf("%d programs pass the full search", n[1])
	}
}

// TestLanePanicsFair checks that symmetry still reduces programs with code that
// cannot panic.
func TestLanePanicsFair(t *testing.T) {
	programs := panicPrograms(harmless)
	programs[0] = valueHelpers + programs[0]
	if n := testLaneSources(t, programs, schedtest.ModelConfig{}); n[0] > 0 || n[2] < len(harmless) {
		t.Errorf("%d programs fail, and symmetry reduces %d of %d", n[0], n[2], n[1])
	}
}

// ownNumber matches the index of a worker in a comparison.
var ownNumber = regexp.MustCompile(`\bi ==`)

// TestLaneValuesCarried passes the numbers in such programs through containers,
// calls and instructions.
func TestLaneValuesCarried(t *testing.T) {
	r := &carrier{Rand: rand.New(rand.NewPCG(7, 8))}
	var programs []string
	for i := range 300 {
		r.setup, r.names = "", 0
		if i%2 == 0 {
			bodies := valueBodies[[]string{"zero", "zero", "narrow", "capacity", "scratch", "address"}[r.IntN(6)]]
			b := bodies[r.IntN(len(bodies))]
			body := ownNumber.ReplaceAllLiteralString(b[2], r.through("int", "i", 1)+" ==")
			programs = append(programs, fmt.Sprintf(valueScenario, i, "done := 0; _ = done; "+b[0]+r.setup, b[1], body))
			continue
		}
		codes := panicking[sortedNames(panicking)[r.IntN(len(panicking))]]
		code := numberX.ReplaceAllLiteralString(codes[r.IntN(len(codes))], "("+r.through("int", "n", 1)+")")
		loop := strings.ReplaceAll(panicLoops[r.IntN(len(panicLoops))], "CODE", "{ _ = n; "+code+" }")
		programs = append(programs, fmt.Sprintf(panicScenario, i, "done := 0; _ = done"+r.setup, loop))
	}
	programs[0] = valueHelpers + checkHelper + programs[0]
	if n := testLaneSources(t, programs, schedtest.ModelConfig{}); n[0] < 250 {
		t.Errorf("%d programs fail", n[0])
	}
}

func sortedNames[T any](m map[string]T) []string {
	var names []string
	for name := range m {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}
