package modeltest

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/loov/schedtest"
)

type orderPair struct{ x, y int }

func (p orderPair) sum(int) int { return p.x }
func (p orderPair) get() int    { return p.x }

type orderNode struct {
	n    int
	big  [3]int
	next *orderNode
	a    []int
	m    map[int]int
	mp   map[orderPair]int
	mb   map[int8]int
	s    string
	b    []byte
	i    any
	f    func(int) int
	st   orderPair
	k    int
	k8   int8
	c    chan int
	g    orderGetter
	ptr  *int
	z    complex128
	u8   uint8
	fl   float64
	ok   bool
}

type orderGetter interface {
	get() int
	sum(int) int
}
type orderSummer interface{ sum(int) int }

func firstInt(x, _ int) int     { return x }
func firstAny(x any, _ int) any { return x }
func firstOf(xs ...int) int     { return xs[0] }
func firstOfAny(xs ...any) any  { return xs[0] }

func orderFresh() *orderNode {
	one := 1
	return &orderNode{n: 1, big: [3]int{1, 1, 1}, next: &orderNode{n: 1, k: 5}, a: []int{1, 1, 1}, m: map[int]int{0: 1, 1: 10}, mp: map[orderPair]int{{1, 1}: 1, {7, 7}: 7}, mb: map[int8]int{1: 1, 7: 7}, s: "1", b: []byte("1"), i: 1,
		f: func(int) int { return 1 }, st: orderPair{1, 1}, k: 0, k8: 1, g: orderPair{1, 1}, ptr: &one, z: 1, u8: 1, fl: 1, ok: true}
}

func (o *orderNode) change() int {
	o.n = 7
	o.big = [3]int{7, 7, 7}
	if o.next != nil {
		o.next.n = 7
	}
	o.a[0], o.a[1] = 7, 70
	o.m[0], o.m[1] = 7, 70
	o.s = "7"
	o.b[0] = '7'
	o.i = 7
	o.f = func(int) int { return 7 }
	o.st = orderPair{7, 7}
	o.k8 = 7
	o.g = orderPair{7, 7}
	*o.ptr = 7
	o.z, o.u8, o.fl, o.ok = 7, 7, 7, false
	return 0
}

//go:noinline
func (o *orderNode) changeNoinline() int { return o.change() }
func (o *orderNode) swap() int           { o.k = 1; return 0 }
func (o *orderNode) redirect() int {
	o.next = &orderNode{n: 7}
	return 0
}

func orderTwo(o *orderNode) (int, int)    { return o.n, o.change() }
func orderReturn(o *orderNode) (int, int) { return o.n + 0, o.changeNoinline() }
func orderNamed(o *orderNode) (x int, y int) {
	x = 1
	inc := func() int { x = 7; return 0 }
	return x, inc()
}
func orderDeferred(o *orderNode) (x int, y int) {
	defer func() { recover() }()
	return o.n, o.change()
}

func orderEach(yield func(int) bool) { yield(0) }

type orderBox[T int | int64] struct{ x T }

func (b *orderBox[T]) set() T                             { b.x = 7; return 0 }
func (b *orderBox[T]) add(y T) T                          { return b.x + b.set() + y }
func orderCallSum[T orderSummer](x T, f func(*T) int) int { return x.sum(f(&x)) }
func (p orderPair) set(r *int, _ int)                     { *r = p.x }
func firstPointer(p *int, _ int) *int                     { return p }
func firstFunc(f func() int, _ int) func() int            { return f }
func (o *orderNode) sumN(int) int                         { return o.n }
func orderInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

type orderCase struct {
	name string
	// open marks an order that depends on the compiler flags, on
	// inlining or on the size of a type. The model refuses it when it
	// makes a difference.
	open bool
	run  func() any
}

func orderCases() []orderCase {
	return []orderCase{
		{"field+call", false, func() any { o := orderFresh(); return o.n + o.change() }},
		{"field+noinline", false, func() any { o := orderFresh(); return o.n + o.changeNoinline() }},
		{"next field", false, func() any { o := orderFresh(); return o.next.n + o.change() }},
		{"next redirect", false, func() any { o := orderFresh(); return o.next.n + o.redirect() }},
		{"arr elem", false, func() any { o := orderFresh(); return o.big[1] + o.change() }},
		{"slice elem", false, func() any { o := orderFresh(); return o.a[0] + o.change() }},
		{"slice index swap", false, func() any { o := orderFresh(); o.a[1] = 9; return o.a[o.k] + o.swap() }},
		{"deref", false, func() any { o := orderFresh(); return *o.ptr + o.change() }},
		{"map elem", true, func() any { o := orderFresh(); return o.m[0] + o.change() }},
		{"map comma", true, func() any { o := orderFresh(); x, y := o.m[0], o.change(); return x + y }},
		{"map key", true, func() any { o := orderFresh(); return o.m[o.k] + o.swap() }},
		{"captured inline lit", false, func() any { x := 1; return x + func() int { x = 7; return 0 }() }},
		{"captured var lit", false, func() any { x := 1; f := func() int { x = 7; return 0 }; return x + f() }},
		{"captured opaque lit", false, func() any { x := 1; f := opaque(func() int { x = 7; return 0 }); return x + f() }},
		{"local address", false, func() any { x := 1; f := func(p *int) int { *p = 7; return 0 }; return x + f(&x) }},
		{"compare", false, func() any { o := orderFresh(); return o.n == 1+o.change() }},
		{"compare 7", false, func() any { o := orderFresh(); return o.n == 7+o.change() }},
		{"compare struct var", false, func() any {
			o := orderFresh()
			return o.st == func() orderPair { o.change(); return orderPair{7, 7} }()
		}},
		{"compare struct lit", false, func() any {
			o := orderFresh()
			return orderPair{o.n, 7} == func() orderPair { o.change(); return orderPair{7, 7} }()
		}},
		{"compare struct local", false, func() any {
			x := orderPair{1, 1}
			return x == func() orderPair { x = orderPair{7, 7}; return orderPair{7, 7} }()
		}},
		{"compare array", false, func() any { o := orderFresh(); return o.big == func() [3]int { o.change(); return [3]int{7, 7, 7} }() }},
		{"compare iface", false, func() any { o := orderFresh(); return o.i == func() any { o.change(); return 7 }() }},
		{"compare iface conc", false, func() any { o := orderFresh(); return o.i == any(7+o.change()) }},
		{"compare string", false, func() any { o := orderFresh(); return o.s == func() string { o.change(); return "7" }() }},
		{"args", false, func() any { o := orderFresh(); return firstInt(o.n, o.change()) }},
		{"args noinline", false, func() any { o := orderFresh(); return opaque(firstInt)(o.n, o.change()) }},
		{"args any int", false, func() any { o := orderFresh(); return firstAny(o.n, o.change()) }},
		{"args any u8", false, func() any { o := orderFresh(); return firstAny(o.u8, o.change()) }},
		{"args any float", false, func() any { o := orderFresh(); return firstAny(o.fl, o.change()) }},
		{"args any complex", true, func() any { o := orderFresh(); return firstAny(o.z, o.change()) }},
		{"args any string", false, func() any { o := orderFresh(); return firstAny(o.s, o.change()) }},
		{"args any struct", true, func() any { o := orderFresh(); return firstAny(o.st, o.change()).(orderPair).x }},
		{"args any array", true, func() any { o := orderFresh(); return firstAny(o.big, o.change()).([3]int)[0] }},
		{"args any struct lit", true, func() any { o := orderFresh(); return firstAny(orderPair{o.n, 2}, o.change()).(orderPair).x }},
		{"args any struct local", true, func() any {
			x := orderPair{1, 1}
			return firstAny(x, func() int { x = orderPair{7, 7}; return 0 }()).(orderPair).x
		}},
		{"args any struct local noinline", true, func() any {
			x := orderPair{1, 1}
			return firstAny(x, opaque(func() int { x = orderPair{7, 7}; return 0 })()).(orderPair).x
		}},
		{"args any slice", false, func() any { o := orderFresh(); return firstAny(o.a[:1], o.change()).([]int)[0] }},
		{"args any ptr elem", false, func() any { o := orderFresh(); return firstAny(o.next, o.redirect()).(*orderNode).n }},
		{"variadic", false, func() any { o := orderFresh(); return firstOf(o.n, o.change()) }},
		{"variadic any", false, func() any { o := orderFresh(); return firstOfAny(o.n, o.change()) }},
		{"variadic any struct lit", true, func() any { o := orderFresh(); return firstOfAny(orderPair{o.n, 2}, o.change()).(orderPair).x }},
		{"sprint", false, func() any { o := orderFresh(); return fmt.Sprint(o.n, o.change()) }},
		{"func value", false, func() any { o := orderFresh(); return o.f(o.change()) }},
		{"func value local", false, func() any {
			f := func(int) int { return 1 }
			return f(func() int { f = func(int) int { return 7 }; return 0 }())
		}},
		{"value receiver", false, func() any { o := orderFresh(); return o.st.sum(o.change()) }},
		{"value receiver local", false, func() any { x := orderPair{1, 1}; return x.sum(func() int { x.x = 7; return 0 }()) }},
		{"iface receiver", true, func() any {
			o := orderFresh()
			var g orderSummer = o.st
			return g.sum(func() int { g = orderPair{7, 7}; return 0 }())
		}},
		{"pointer receiver", false, func() any { o := orderFresh(); return o.next.sumN(o.redirect()) }},
		{"embedded iface chain", false, func() any { o := orderFresh(); return o.g.get() + o.change() }},
		{"slice lit", false, func() any { o := orderFresh(); return []int{o.n, o.change()}[0] }},
		{"array lit", false, func() any { o := orderFresh(); return [2]int{o.n, o.change()}[0] }},
		{"struct lit", false, func() any { o := orderFresh(); return orderPair{o.n, o.change()}.x }},
		{"struct lit var", false, func() any { o := orderFresh(); p := orderPair{o.n, o.change()}; return p.x }},
		{"struct lit field", false, func() any { o := orderFresh(); q := orderFresh(); q.st = orderPair{o.n, o.change()}; return q.st.x }},
		{"pointer lit", false, func() any { o := orderFresh(); p := &orderPair{o.n, o.change()}; return p.x }},
		{"nested lit", false, func() any { o := orderFresh(); p := []orderPair{{o.n, 2}, {3, o.change()}}; return p[0].x }},
		{"map lit same entry", false, func() any {
			o := orderFresh()
			return map[int]int{o.n: o.change()}[7] == 0 && len(map[int]int{o.n: 1}) == 1
		}},
		{"map lit key", false, func() any { o := orderFresh(); m := map[int]int{o.n: o.change()}; _, ok := m[7]; return ok }},
		{"map lit key slow", true, func() any {
			o := orderFresh()
			m := map[orderPair]int{o.st: o.change()}
			_, ok := m[orderPair{7, 7}]
			return ok
		}},
		{"map lit key slow lit", true, func() any {
			o := orderFresh()
			m := map[orderPair]int{{o.n, 7}: o.change()}
			_, ok := m[orderPair{7, 7}]
			return ok
		}},
		{"map lit key int8", true, func() any { o := orderFresh(); m := map[int8]int{o.k8: o.change()}; _, ok := m[7]; return ok }},
		{"map lit earlier entry", false, func() any { o := orderFresh(); m := map[string]int{"a": o.n, "b": o.change()}; return m["a"] }},
		{"map lit then", false, func() any { o := orderFresh(); return firstInt(o.n, len(map[int]int{1: o.change()})) }},
		{"return", false, func() any { x, _ := orderTwo(orderFresh()); return x }},
		{"return noinline", false, func() any { x, _ := orderReturn(orderFresh()); return x }},
		{"return named", false, func() any { x, _ := orderNamed(orderFresh()); return x }},
		{"return defer", false, func() any { x, _ := orderDeferred(orderFresh()); return x }},
		{"return conv", false, func() any {
			x, _ := func() (any, int) { o := orderFresh(); return o.n, o.change() }()
			return x
		}},
		{"return struct conv", true, func() any {
			x, _ := func() (any, int) { o := orderFresh(); return orderPair{o.n, 1}, o.change() }()
			return x.(orderPair).x
		}},
		{"define", false, func() any { o := orderFresh(); x, y := o.n, o.change(); return x + y }},
		{"var", false, func() any { o := orderFresh(); var x, y = o.n, o.change(); return x + y }},
		{"var typed any", false, func() any { o := orderFresh(); var x, y any = o.n, o.change(); _ = y; return x }},
		{"assign", false, func() any { o := orderFresh(); var x, y int; x, y = o.n, o.change(); return x + y }},
		{"assign lhs base", false, func() any { o := orderFresh(); old := o.next; o.next.k = o.redirect() + 3; return old.k }},
		{"assign lhs index", false, func() any { o := orderFresh(); a := o.a; a[o.k] = o.swap() + 9; return a[1] }},
		{"assign lhs slice", false, func() any {
			o := orderFresh()
			old := o.a
			o.a[0] = func() int { o.a = []int{0}; return 9 }()
			return old[0]
		}},
		{"assign lhs map key", false, func() any { o := orderFresh(); o.m[o.k] = o.swap() + 9; return o.m[1] }},
		{"assign lhs map", false, func() any {
			o := orderFresh()
			old := o.m
			o.m[0] = func() int { o.m = map[int]int{}; return 9 }()
			return old[0]
		}},
		{"assign lhs map slow key", true, func() any { o := orderFresh(); o.mp[o.st] = o.change() + 9; return o.mp[orderPair{7, 7}] }},
		{"assign lhs map slow lit", true, func() any {
			o := orderFresh()
			o.mp[orderPair{o.n, o.n}] = o.change() + 9
			return o.mp[orderPair{7, 7}]
		}},
		{"assign lhs deref", false, func() any { p := new(int); q := p; r := new(int); *p = func() int { p = r; return 9 }(); return *q }},
		{"op assign", false, func() any { o := orderFresh(); o.n += o.change(); return o.n }},
		{"op assign call left", false, func() any { o := orderFresh(); o.n = o.n + o.change(); return o.n }},
		{"op assign map", false, func() any { o := orderFresh(); o.m[0] += o.change(); return o.m[0] }},
		{"op assign map key", false, func() any { o := orderFresh(); o.m[o.k] += o.swap() + 5; return o.m[1] }},
		{"op assign base", false, func() any { o := orderFresh(); old := o.next; o.next.k += o.redirect() + 3; return old.k }},
		{"op assign local", false, func() any { x := 1; x += func() int { x = 7; return 0 }(); return x }},
		{"tuple lhs", false, func() any {
			o := orderFresh()
			a := o.a
			a[o.k], _ = func() (int, int) { return 9, o.swap() }()
			return a[1]
		}},
		{"recv lhs", false, func() any {
			o := orderFresh()
			c := make(chan int)
			go func() { o.k = 1; c <- 9 }()
			a := o.a
			a[o.k] = <-c
			return a[1]
		}},
		{"recv ok lhs", false, func() any {
			o := orderFresh()
			c := make(chan int)
			go func() { o.k = 1; c <- 9 }()
			a := o.a
			var ok bool
			a[o.k], ok = <-c
			_ = ok
			return a[1]
		}},
		{"recv", false, func() any {
			o := orderFresh()
			c := make(chan int)
			go func() { c <- o.change() }()
			return o.n + <-c
		}},
		{"recv args", false, func() any {
			o := orderFresh()
			c := make(chan int)
			go func() { c <- o.change() }()
			return firstInt(o.n, <-c)
		}},
		{"index value", false, func() any { o := orderFresh(); return o.a[o.swap()] + o.k }},
		{"index base", false, func() any { o := orderFresh(); return o.a[func() int { o.a = []int{7}; return 0 }()] }},
		{"index array base", false, func() any { o := orderFresh(); return o.big[o.change()] }},
		{"index string", false, func() any { o := orderFresh(); return o.s[o.change()] }},
		{"index map base", false, func() any { o := orderFresh(); return o.m[func() int { o.m = map[int]int{0: 7}; return 0 }()] }},
		{"index index", false, func() any { o := orderFresh(); o.a[1] = 1; return [][]int{{1, 1}, {7, 7}}[o.k][o.swap()] }},
		{"slice base", false, func() any { o := orderFresh(); return o.a[func() int { o.a = []int{7}; return 0 }():][0] }},
		{"slice low", false, func() any { o := orderFresh(); return len(o.a[o.k:func() int { o.k = 1; return 3 }()]) }},
		{"slice low variable", false, func() any { k, a := 0, []int{1, 1, 1}; return len(a[k:func() int { k = 1; return 3 }()]) }},
		{"slice high", false, func() any {
			o := orderFresh()
			return cap(o.a[0:o.n:func() int { o.n = 3; return 3 }()][:0]) + len(o.a[0:o.n])
		}},
		{"map append key variable", false, func() any {
			m, k := map[string][]int{}, "a"
			m[k] = append(m[k], func() int { k = "b"; return 0 }())
			return len(m["b"])
		}},
		{"map append key uint64", false, func() any {
			m, k := map[uint64][]int{}, uint64(0)
			m[k] = append(m[k], func() int { k = 1; return 0 }())
			return len(m[1])
		}},
		{"map append key struct", true, func() any {
			m, k := map[orderPair][]int{}, orderPair{}
			m[k] = append(m[k], func() int { k.x = 1; return 0 }())
			return len(m[orderPair{1, 0}])
		}},
		{"map append key field", false, func() any {
			m, o := map[string][]int{}, orderFresh()
			m[o.s] = append(m[o.s], o.change())
			return len(m["1"])
		}},
		{"array literal in interface", true, func() any {
			o := orderFresh()
			return firstAny([1]int{o.n}, o.change()).([1]int)[0]
		}},
		{"index of call result", false, func() any {
			n := 0
			next := func() int { n++; return n }
			text := func() string { return "0123456789"[next():] }
			return int(text()[next()]-'0')*10 + n
		}},
		{"index of call results", false, func() any {
			n := 0
			next := func() int { n = n*2 + 1; return n }
			row := func() [2][4]int { return [2][4]int{{next()}, {next(), next()}} }
			return row()[n%2][next()%4]*100 + n
		}},
		{"map literal index of call result", false, func() any {
			o := orderFresh()
			row := func(int) [2]int { return [2]int{1, 2} }
			return row(o.change())[map[int]int{0: o.n & 1}[0]]
		}},
		{"map index of call result", false, func() any {
			m := map[int]int{0: 0}
			row := func() [2]int { m[0] = 1; return [2]int{1, 2} }
			return row()[m[0]]
		}},
		{"index of call result with a condition", false, func() any {
			o := orderFresh()
			row := func(b bool) [2]int { return [2]int{orderInt(b), 5} }
			return row(o.n == 1 && o.change() > 0)[o.n&1]
		}},
		{"index of slice of string", false, func() any {
			s := "0123456789"
			return int(s[1:][func() int { s = "abcdef"; return 3 }()] - '0')
		}},
		{"index of string variable", false, func() any {
			s := "0123456789"
			return int(s[func() int { s = "abcdef"; return 3 }()] - '0')
		}},
		{"slice then", false, func() any { o := orderFresh(); return len(o.a[o.k:]) + o.swap() }},
		{"slice then arg", false, func() any { o := orderFresh(); x := 1; return firstInt(len(o.a[x:]), func() int { x = 3; return 0 }()) }},
		{"slice string", false, func() any { o := orderFresh(); return o.s[o.change():] }},
		{"len then", false, func() any { o := orderFresh(); return len(o.a) + func() int { o.a = nil; return 0 }() }},
		{"cap then", false, func() any { o := orderFresh(); return cap(o.a) + func() int { o.a = nil; return 0 }() }},
		{"min then", false, func() any { o := orderFresh(); return min(o.n, 100) + o.change() }},
		{"real then", false, func() any { o := orderFresh(); return real(o.z) + float64(o.change()) }},
		{"append then", false, func() any { o := orderFresh(); return firstInt(append([]int{}, o.n)[0], o.change()) }},
		{"append args", false, func() any { o := orderFresh(); return append([]int{}, o.n, o.change())[0] }},
		{"append base", false, func() any { o := orderFresh(); return append(o.a, func() int { o.a = []int{7}; return 0 }())[0] }},
		{"append self", false, func() any {
			o := orderFresh()
			o.a = append(o.a, func() int { o.a = []int{7}; return 0 }())
			return o.a[0]
		}},
		{"map append key", false, func() any {
			m := map[int][]int{}
			k := 0
			m[k] = append(m[k], func() int { k = 1; return 0 }())
			return len(m[1])
		}},
		{"map append args", false, func() any {
			o := orderFresh()
			m := map[int][]int{}
			m[0] = append(m[0], o.n, o.change())
			return m[0][0]
		}},
		{"copy args", false, func() any { o := orderFresh(); d := []int{0}; copy(d, append(o.a[:0:0], o.n, o.change())); return d[0] }},
		{"string concat", false, func() any { o := orderFresh(); return o.s + func() string { o.change(); return "" }() }},
		{"string concat3", false, func() any { o := orderFresh(); return "a" + o.s + func() string { o.change(); return "" }() }},
		{"string op assign", false, func() any { o := orderFresh(); o.s += func() string { o.change(); return "" }(); return o.s }},
		{"conv int", false, func() any { o := orderFresh(); return int8(o.n) + int8(o.change()) }},
		{"conv float", false, func() any { o := orderFresh(); return float64(o.n) + float64(o.change()) }},
		{"conv bytes to string", false, func() any { o := orderFresh(); return string(o.b) + func() string { o.change(); return "" }() }},
		{"conv string to bytes", false, func() any { o := orderFresh(); return firstInt(int([]byte(o.s)[0]), o.change()) }},
		{"conv iface", false, func() any { o := orderFresh(); return firstAny(any(o.n), o.change()) }},
		{"assert int", false, func() any { o := orderFresh(); return o.i.(int) + o.change() }},
		{"assert ptr", true, func() any {
			var i any = &orderPair{1, 1}
			return i.(*orderPair).x + func() int { i = &orderPair{7, 7}; return 0 }()
		}},
		{"logic left", false, func() any { o := orderFresh(); return firstAny(o.ok || false, o.change()) }},
		{"logic later", false, func() any {
			o := orderFresh()
			return firstAny(o.n, firstInt(0, 0)) == 1 && firstAny(o.n, orderInt(o.ok && o.change() == 0)) == 7
		}},
		{"cond", false, func() any {
			o := orderFresh()
			if o.n == 7+o.change() {
				return 7
			}
			return 1
		}},
		{"cond and", false, func() any {
			o := orderFresh()
			if o.n == 1 && o.change() == 0 {
				return 1
			}
			return 7
		}},
		{"for cond", false, func() any {
			o := orderFresh()
			for o.n == 7+o.change() {
				return 7
			}
			return 1
		}},
		{"switch tag", false, func() any {
			o := orderFresh()
			switch o.n + o.change() {
			case 7:
				return 7
			}
			return 1
		}},
		{"switch case", false, func() any {
			o := orderFresh()
			switch 7 {
			case o.n + o.change():
				return 7
			}
			return 1
		}},
		{"switch tag case", false, func() any {
			o := orderFresh()
			switch o.n {
			case 7 + o.change():
				return 7
			}
			return 1
		}},
		{"switch local tag case", false, func() any {
			x := 1
			switch x {
			case func() int { x = 7; return 7 }():
				return 7
			}
			return 1
		}},
		{"not", false, func() any { o := orderFresh(); return !o.ok == (o.change() == 0) }},
		{"neg", false, func() any { o := orderFresh(); return -o.n - o.change() }},
		{"address of field", false, func() any {
			o := orderFresh()
			return *firstPointer(&o.next.n, func() int { o.next = &orderNode{n: 7}; return 0 }())
		}},
		{"method value", false, func() any { o := orderFresh(); return firstFunc(o.st.get, o.change())() }},
		{"method value later", false, func() any { o := orderFresh(); return firstAny(o.n, firstFunc(o.st.get, 0)()) }},
		{"closure by value", false, func() any { o := orderFresh(); return firstFunc(func() int { return o.n }, o.change())() }},
		{"go args", false, func() any {
			o := orderFresh()
			c := make(chan int)
			go func(x, _ int) { c <- x }(o.n, o.change())
			return <-c
		}},
		{"go func", false, func() any {
			o := orderFresh()
			c := make(chan int)
			f := func(int) { c <- 1 }
			go f(func() int { f = func(int) { c <- 7 }; return 0 }())
			_ = o
			return <-c
		}},
		{"defer args", false, func() any {
			o := orderFresh()
			r := 0
			func() { defer func(x, _ int) { r = x }(o.n, o.change()) }()
			return r
		}},
		{"defer recv", false, func() any { o := orderFresh(); r := 0; func() { defer o.st.set(&r, o.change()) }(); return r }},
		{"send chan", false, func() any {
			a, b := make(chan int, 1), make(chan int, 1)
			c := a
			c <- func() int { c = b; return 0 }()
			return len(b)
		}},
		{"send value", false, func() any { o := orderFresh(); c := make(chan int, 1); c <- o.n + o.change(); return <-c }},
		{"select chan", false, func() any {
			a, b := make(chan int, 1), make(chan int, 1)
			c := a
			select {
			case c <- func() int { c = b; return 0 }():
			default:
			}
			return len(b)
		}},
		{"select single chan", false, func() any {
			a, b := make(chan int, 1), make(chan int, 1)
			c := a
			select {
			case c <- func() int { c = b; return 0 }():
			}
			return len(b)
		}},
		{"select value", false, func() any {
			o := orderFresh()
			c, d := make(chan int, 1), make(chan int)
			select {
			case c <- o.n + o.change():
			case <-d:
			}
			return <-c
		}},
		{"select two cases", false, func() any {
			o := orderFresh()
			c, d := make(chan int, 1), make(chan int)
			select {
			case c <- o.n:
			case d <- o.change():
			}
			return <-c
		}},
		{"select recv lhs", false, func() any {
			o := orderFresh()
			c := make(chan int, 1)
			c <- 9
			a := o.a
			select {
			case a[o.swap()+o.k] = <-c:
			}
			return a[1]
		}},
		{"range operand", false, func() any {
			o := orderFresh()
			for _, x := range []int{o.n, o.change()} {
				return x
			}
			return 0
		}},
		{"range int", false, func() any {
			o := orderFresh()
			n := 0
			for range o.n + o.change() {
				n++
			}
			return n
		}},
		{"range func body", false, func() any {
			x := 1
			r := 0
			for range orderEach {
				r = x + func() int { x = 7; return 0 }()
			}
			return r
		}},
		{"range func later", false, func() any {
			x := 1
			return x + func() int {
				for range orderEach {
					x = 7
				}
				return 0
			}()
		}},
		{"range func return", false, func() any {
			f := func(o *orderNode) (int, int) {
				for range orderEach {
					return o.n, o.change()
				}
				return 0, 0
			}
			x, _ := f(orderFresh())
			return x
		}},
		{"nil deref then", false, func() any {
			var o *orderNode
			did := 0
			func() {
				defer func() { recover() }()
				_ = o.n + func() int { did = 7; return 0 }()
			}()
			return did
		}},
		{"nil deref fixed", false, func() any { var o *orderNode; return o.n + func() int { o = &orderNode{n: 7}; return 0 }() }},
		{"div then", false, func() any {
			z, did := 0, 0
			func() {
				defer func() { recover() }()
				_ = opaque(1/z + func() int { did = 7; return 0 }())
			}()
			return did
		}},
		{"index panic then", false, func() any {
			a, did := []int{}, 0
			func() {
				defer func() { recover() }()
				_ = opaque(a[did] + func() int { did = 7; return 0 }())
			}()
			return did
		}},
		{"assert panic then", false, func() any {
			var i any = "x"
			did := 0
			func() {
				defer func() { recover() }()
				_ = opaque(i.(int) + func() int { did = 7; return 0 }())
			}()
			return did
		}},
		{"assert ptr panic then", true, func() any {
			var i any = "x"
			did := 0
			func() {
				defer func() { recover() }()
				_ = opaque(i.(*orderPair).x + func() int { did = 7; return 0 }())
			}()
			return did
		}},
		{"iface compare panic then", false, func() any {
			var i any = []int{}
			did := 0
			func() {
				defer func() { recover() }()
				_ = opaque(firstInt(orderInt(i == i), func() int { did = 7; return 0 }()))
			}()
			return did
		}},
		{"new expr then", false, func() any { o := orderFresh(); return *firstPointer(new(o.n), o.change()) }},
		{"make then", false, func() any { o := orderFresh(); return firstInt(len(make([]int, o.n)), o.change()) }},
		{"paren call chain", false, func() any { o := orderFresh(); return (o.n + (o.k + o.change())) }},
		{"nested call arg", false, func() any { o := orderFresh(); return firstInt(firstInt(o.n, 0), o.change()) }},
		{"nested call arg2", false, func() any { o := orderFresh(); return firstInt(firstInt(o.n, o.change()), 0) }},
		{"left call then var", false, func() any { o := orderFresh(); return firstInt(o.change(), 0) + o.n }},
		{"call var call", false, func() any { o := orderFresh(); return firstInt(0, 0) + o.n + o.change() }},
		{"stored interface receiver", false, func() any {
			o := orderFresh()
			return o.g.sum(opaque(func() int { o.g = orderPair{7, 7}; return 0 })())
		}},
		{"embedded interface receiver", false, func() any {
			o := struct{ orderSummer }{orderPair{1, 1}}
			return o.sum(opaque(func() int { o.orderSummer = orderPair{7, 7}; return 0 })())
		}},
		{"interface method expression", false, func() any { o := orderFresh(); return orderGetter.sum(o.g, o.change()) }},
		{"generic value receiver", false, func() any { return orderCallSum(orderPair{1, 1}, func(p *orderPair) int { p.x = 7; return 0 }) }},
		{"nil interface receiver", false, func() any {
			o, did := &orderNode{}, 0
			recoveredText(func() { o.g.sum(func() int { did = 7; return 0 }()) })
			return did
		}},
		{"nil function", false, func() any {
			o, did := &orderNode{}, 0
			recoveredText(func() { o.f(func() int { did = 7; return 0 }()) })
			return did
		}},
		{"nil value receiver", false, func() any {
			var o *orderNode
			did := 0
			recoveredText(func() { o.st.sum(func() int { did = 7; return 0 }()) })
			return did
		}},
		{"pointer literal in interface", true, func() any {
			a, b := 1, 7
			p := struct{ p *int }{&a}
			return *firstAny(p, opaque(func() int { p.p = &b; return 0 })()).(struct{ p *int }).p
		}},
		{"interface to interface", false, func() any { o := orderFresh(); return firstAny(o.i, o.change()) }},
		{"struct conversion compare", false, func() any {
			o := orderFresh()
			type other orderPair
			return other(o.st) == func() other { o.change(); return other{7, 7} }()
		}},
		{"array pointer index", false, func() any { p := &[2]int{1, 1}; return p[0] + func() int { p = &[2]int{7, 7}; return 0 }() }},
		{"loop local", false, func() any {
			n := 0
			for i := range 3 {
				x := i
				n = n*10 + x + func() int { x += 1; return 0 }()
			}
			return n
		}},
		{"ranged element", false, func() any {
			s, n := []int{1, 2}, 0
			for _, x := range s {
				n = n*10 + x + func() int { s[0], s[1] = 7, 7; return 0 }()
			}
			return n
		}},
		{"earlier statement", false, func() any { o := orderFresh(); x := o.n; return x + o.change() }},
		{"earlier address", false, func() any { o := orderFresh(); p := &o.next.n; return *p + o.redirect() }},
		{"earlier conversion", false, func() any { o := orderFresh(); var x any = o.n; return firstAny(x, o.change()) }},
		{"earlier type switch", false, func() any {
			o := orderFresh()
			switch x := o.i.(type) {
			case int:
				return x + o.change()
			}
			return 0
		}},
		{"earlier struct copy", false, func() any { o := orderFresh(); x := o.st; return x.x + o.change() }},
		{"generic operand", false, func() any { b := orderBox[int]{x: 1}; return b.add(0) }},
		{"later append", false, func() any { a := []int{1, 1}; return a[1] + len(append(a[:1], 7)) }},
		{"later copy", false, func() any { a := []int{1, 1}; return a[0] + copy(a, []int{6}) }},
		{"later map literal", false, func() any { o := orderFresh(); return o.n + len(map[int]int{1: o.change()}) - 1 }},
		{"call result index", false, func() any { o := orderFresh(); return []int{0, 1, 2, 3, 4, 5, 6, 7}[o.n+o.change()] }},
		{"both sides", false, func() any { o := orderFresh(); return (o.n + o.next.n) * (1 + o.change() + o.k) }},
		{"logical then variable", false, func() any { o := orderFresh(); return firstInt(o.n, orderInt(o.ok && o.change() == 0)) }},
		{"logical skipped", false, func() any { o := orderFresh(); return firstInt(o.n, orderInt(!o.ok && o.change() == 0)) }},
		{"nested logical", false, func() any {
			o := orderFresh()
			return firstInt(o.n, orderInt(o.ok && (o.k == 1 || o.change() == 0)))
		}},
		{"logical in value", false, func() any { o := orderFresh(); return firstAny(o.n == 1 && o.change() == 0 && o.n == 7, 0) }},
	}
}

func orderNumber(x any) int {
	switch x := x.(type) {
	case int:
		return x
	case int8:
		return int(x)
	case uint8:
		return int(x)
	case float64:
		return int(x)
	case complex128:
		return int(real(x))
	case string:
		n := 0
		for _, b := range []byte(x) {
			n = n*256 + int(b)
		}
		return n
	case bool:
		return orderInt(x)
	}
	panic("unexpected result")
}

// TestOperandOrder compares the order in which the compiler and the model
// read the operands of an expression that a later operand changes.
func TestOperandOrder(t *testing.T) {
	for i, tc := range orderCases() {
		t.Run(tc.name, func(t *testing.T) {
			want := orderNumber(tc.run())
			m, err := schedtest.CompileCase([2]int{i, want}, func(s *schedtest.Scenario, in [2]int) {
				s.Go("", func(a *schedtest.Actor) {
					if got := orderNumber(orderCases()[in[0]].run()); got != in[1] {
						a.Fatalf("got %d, want %d", got, in[1])
					}
				})
			})
			if err != nil {
				t.Fatal(err)
			}
			_, err = m.Explore(schedtest.Options{})
			var limit schedtest.Limitation
			if tc.open {
				if !errors.As(err, &limit) || !strings.Contains(err.Error(), "operand_order_test.go:") {
					t.Fatalf("want a limitation, got %v", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
		})
	}
}

// TestOperandOrderCondition refuses a call before an index that contains a
// condition, which go/ssa evaluates in another order.
func TestOperandOrderCondition(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("", func(a *schedtest.Actor) {
			o := orderFresh()
			_ = strings.Repeat("a", o.n)[orderInt(o.k == 1 && o.change() == 0)]
		})
	})
	if err == nil {
		_, err = m.Explore(schedtest.Options{})
	}
	if _, ok := errors.AsType[schedtest.Limitation](err); !ok || !strings.Contains(err.Error(), "operand_order_test.go:") || !strings.Contains(err.Error(), "before an index") {
		t.Fatalf("want a limitation, got %v", err)
	}
}

var orderShared int

func orderLocked(mu *sync.Mutex, n *int) int {
	mu.Lock()
	defer mu.Unlock()
	return *n
}

// TestOperandOrderActors lets another actor change an operand while a later
// operand of the same statement waits.
func TestOperandOrderActors(t *testing.T) {
	setups := map[string]func(*schedtest.Scenario){
		"receive": func(s *schedtest.Scenario) {
			r := &orderNode{n: 1}
			done := make(chan int)
			s.Go("reader", func(a *schedtest.Actor) {
				if got := r.n*10 + <-done; got != 72 {
					a.Fatal(got)
				}
			})
			s.Go("writer", func(*schedtest.Actor) {
				r.n = 7
				done <- 2
			})
		},
		"global": func(s *schedtest.Scenario) {
			orderShared = 1
			done := make(chan int, 1)
			s.Go("reader", func(a *schedtest.Actor) {
				if got := orderShared*10 + <-done; got != 72 {
					a.Fatal(got)
				}
			})
			s.Go("writer", func(*schedtest.Actor) {
				orderShared = 7
				done <- 2
			})
		},
		"wait": func(s *schedtest.Scenario) {
			var wg sync.WaitGroup
			var a2 [2]int
			wg.Add(1)
			wait := func() int { wg.Wait(); return 1 }
			s.Go("reader", func(a *schedtest.Actor) {
				if got := a2[0]*10 + a2[wait()]; got != 78 {
					a.Fatal(got)
				}
			})
			s.Go("writer", func(*schedtest.Actor) {
				a2 = [2]int{7, 8}
				wg.Done()
			})
		},
		"atomic": func(s *schedtest.Scenario) {
			var x int
			var ready atomic.Int32
			var mu sync.Mutex
			s.Go("reader", func(a *schedtest.Actor) {
				if ready.Load() == 0 {
					return
				}
				if got := x*10 + orderLocked(&mu, &x); got != 77 {
					a.Fatal(got)
				}
			})
			s.Go("writer", func(*schedtest.Actor) {
				mu.Lock()
				x = 7
				mu.Unlock()
				ready.Store(1)
			})
		},
	}
	for name, setup := range setups {
		for _, shared := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/shared%t", name, shared), func(t *testing.T) {
				m, err := schedtest.ModelConfig{SharedMemory: shared}.Compile(setup)
				if err != nil {
					t.Fatal(err)
				}
				for _, opts := range []schedtest.Options{
					{}, {Workers: 2}, {Reduction: schedtest.ReductionPartialOrder}, {Reduction: schedtest.ReductionDynamicOrder},
					{Reduction: schedtest.ReductionDPOR}, {Reduction: schedtest.ReductionEntry},
				} {
					opts.Verify = opts.Workers == 0
					if _, err := m.Explore(opts); err != nil {
						t.Errorf("%+v: %v", opts, err)
					}
				}
			})
		}
	}
}

type orderSlot struct{ a, b int }

// TestOperandOrderLanes checks that the scan of the lanes follows an operand that
// the model reads twice, before and after a receive in the same statement.
func TestOperandOrderLanes(t *testing.T) {
	const merges, refused, differs = "", "no states merge", "changes this operand"
	for _, test := range []struct {
		name, want string
		setup      func(*schedtest.Scenario)
	}{
		{"own", merges, func(s *schedtest.Scenario) {
			slots, turn := make([]orderSlot, 2), make(chan int, 2)
			for id := range worker(2) {
				s.Go("worker", func(a *schedtest.Actor) {
					slots[id].a = 1 + a.Choose("value", 2)
					if any(slots[id]) == any(orderSlot{a: <-turn}) {
						slots[id].b = 1
					}
				})
			}
			s.Go("feed", func(*schedtest.Actor) { turn <- 1; turn <- 1 })
			schedtest.Lanes(s, 0, slots)
		}},
		{"first", refused, func(s *schedtest.Scenario) {
			slots, turn := make([]orderSlot, 3), make(chan int, 3)
			for id := range worker(3) {
				s.Go("worker", func(*schedtest.Actor) { slots[id].a = 1; turn <- 1 })
			}
			// Only the check of the two reads depends on the first slot.
			one := func() int { return 1 }
			s.Go("reader", func(*schedtest.Actor) {
				for range slots {
					<-turn
				}
				_ = any(slots[0]) == any(orderSlot{a: one()})
			})
			schedtest.Lanes(s, 0, slots)
		}},
		{"changed", differs, func(s *schedtest.Scenario) {
			slots, turn := make([]orderSlot, 3), make(chan int, 3)
			for id := range worker(3) {
				s.Go("worker", func(a *schedtest.Actor) {
					if any(slots[id]) == any(orderSlot{a: <-turn}) {
						a.Step("equal")
					}
				})
			}
			s.Go("feed", func(*schedtest.Actor) {
				for i := range slots {
					slots[i].a = 1
				}
				turn <- 1
				turn <- 1
				turn <- 1
			})
			schedtest.Lanes(s, 0, slots)
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			m, err := schedtest.Compile(test.setup)
			if err != nil {
				t.Fatal(err)
			}
			full, fullErr := m.Explore(schedtest.Options{})
			got, err := m.Explore(schedtest.Options{Symmetry: true, Verify: test.want == merges})
			if strings.Contains(fmt.Sprint(err), "symmetry unavailable") || (err == nil) != (fullErr == nil) {
				t.Fatalf("got %v with symmetry, want %v", err, fullErr)
			}
			why := m.Explain(schedtest.Options{Symmetry: true})
			switch test.want {
			case merges:
				if err != nil || got.States >= full.States {
					t.Errorf("%d of %d states, %v", got.States, full.States, err)
				}
			case refused:
				if !strings.Contains(why, refused) {
					t.Errorf("states merge: %s", why)
				}
			case differs:
				if err == nil || !strings.Contains(err.Error(), differs) {
					t.Errorf("got %v, want %q", err, differs)
				}
			}
		})
	}
}
