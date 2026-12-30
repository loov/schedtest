package modeltest

import (
	_ "embed"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"maps"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

// laneSource writes random programs with n workers.
type laneSource struct {
	*rand.Rand
	n int
}

func (r laneSource) pick(options ...string) string { return options[r.IntN(len(options))] }

// index returns a number computed from the index, or a constant.
func (r laneSource) index(depth int) string {
	n := 11
	if depth > 1 {
		n = 5
	}
	switch k := r.IntN(n); k {
	case 0, 1, 2:
		return "int(id)"
	case 3:
		return strconv.Itoa(r.IntN(3))
	case 4:
		return "a.Index()"
	case 5:
		return "(" + r.index(depth+1) + "+1)%3"
	case 6:
		return r.index(depth+1) + "/2"
	case 7:
		return "(2-" + r.index(depth+1) + ")"
	case 8:
		return "func(i int) int { return " + r.pick("i", "i/2", "(i+1)%3") + " }(" + r.index(depth+1) + ")"
	case 9:
		return "int(own())"
	default:
		return "clamp(" + r.index(depth+1) + ")"
	}
}

// laneThrough lists, for each kind of instruction that managed frames execute,
// expressions that pass the number V through it.
var laneThrough = map[string][]string{
	"Alloc":           {"func() int { var x [2]int; x[1] = V; p := &x; return p[1] }()", "*addr(V)"},
	"BinOp":           {"(V + 1)", "(V*2 - 1)", "(V ^ 1)", "flag(V > 0)", "flag(1 == V)", "flag(pair{V, 7} == pair{1, 7})", "flag([2]int{V, 7} != [2]int{1, 7})", "flag(any(V) == any(1))", "len(\"a\" + strconv.Itoa(V))"},
	"Call":            {"same(V)", "head(V, 7)", "value(num(V)).value()", "num(V).value()", "num.value(num(V))", "min(V, 1)", "max(V, 0)", "len(make([]int, V))", "cap(make([]int, V, 2+V))", "append([]int{V}, 7)[0]", "append([]int{}, V)[0]", "func() int { x := []int{7}; copy(x, []int{V}); return x[0] }()", "flag(strconv.Itoa(V)[0:1] == \"1\")", "len(strings.Repeat(\"a\", V))", "bits.OnesCount(uint(V))", "flag(strings.HasPrefix(fmt.Sprintf(\"%d\", V), \"1\"))", "len(fmt.Sprint(V + 9))", "len(errors.New(strings.Repeat(\"a\", V)).Error())", "len(fmt.Errorf(\"%d\", V+9).Error())", "flag(slices.Contains([]int{V, 7}, 1))", "context.WithValue(context.Background(), num(0), V).Value(num(0)).(int)", "func() int { var x atomic.Int64; x.Store(int64(V)); return int(x.Load()) }()", "func() (x int) { var once sync.Once; once.Do(func() { x = V }); return x }()", "int(time.Duration(V).Nanoseconds())", "func() (x int) { defer func() { x = recover().(int) }(); panic(V) }()"},
	"ChangeInterface": {"any(value(num(V))).(value).value()"},
	"ChangeType":      {"int(worker(V))", "[]int(ints{V, 7})[0]"},
	"Convert":         {"int(int8(V))", "int(uint(V))", "int([]byte(strconv.Itoa(V))[0] - '0')", "len(string(make([]byte, V)))"},
	"Defer":           {"func() (x int) { defer func(v int) { x = v }(V); return 0 }()", "func() (x int) { v := V; defer func() { x = v }(); return 0 }()"},
	"Extract":         {"second(7, V)", "func() int { x, ok := map[int]int{1: V}[1]; return x * flag(ok) }()"},
	"Field":           {"both(V).a", "nested(V).p.b", "map[int]pair{1: {V, 7}}[1].a"},
	"FieldAddr":       {"(&pair{7, V}).b", "func() int { x := pair{V, 7}; p := &x.a; return *p }()", "func() int { x := outer{p: pair{7, V}}; y := x; return y.p.b }()"},
	"Go":              {"func() int { var x int; done := make(chan bool); go func(v int) { x = v; close(done) }(V); <-done; return x }()"},
	"If":              {"func() int { if V > 0 { return 1 }; return 0 }()", "func() int { switch V { case 1: return 5; case 0: return 0 }; return 7 }()"},
	"Index":           {"[2]int{V, 7}[0]", "array(V)[0]", "array(V)[same(0)]", "int(\"01234\"[V] - '0')", "[3]int{0, 1, 2}[V]", "func() int { x := [2][2]int{{7, 7}, {7, V}}; y := x[1]; return y[1] }()"},
	"IndexAddr":       {"[]int{V, 7}[0]", "[]int{0, 1, 5}[V]", "func() int { x := []pair{{V, 7}}; x[0].b = 0; return x[0].a }()"},
	"Jump":            {"func() int { n := 0; for range V { n++ }; return n }()"},
	"Lookup":          {"map[int]int{1: V}[1]", "map[int]int{V: 1}[1]", "map[int]int{1: 1}[V]"},
	"MakeChan":        {"cap(make(chan int, V))"},
	"MakeClosure":     {"func() int { x := V; return func() int { return x }() }()", "func() int { f := num(V).value; return f() }()", "call(func() int { return V })"},
	"MakeInterface":   {"any(V).(int)", "any(both(V)).(pair).a", "any(&pair{V, 7}).(*pair).a"},
	"MakeMap":         {"len(map[int]bool{same(V): true, 1: true})"},
	"MakeSlice":       {"len(make([]int, V))"},
	"MapUpdate":       {"func() int { m := map[int]int{}; m[1] = V; return m[1] }()", "func() int { m := map[int]int{}; m[V] = 1; return m[1] }()", "func() int { m := map[int]int{0: 1, 1: 1}; delete(m, V); return m[1] }()", "func() int { m := map[pair]int{}; m[pair{V, 7}]++; return m[pair{1, 7}] }()"},
	"Next":            {"func() int { x := 0; for k := range map[int]bool{V: true} { x = k }; return x }()", "func() int { x := 0; for _, v := range map[int]int{1: V} { x = v }; return x }()"},
	"Panic":           {"func() (x int) { defer func() { x, _ = recover().(int) }(); if V > 0 { panic(1) }; return 0 }()"},
	"Phi":             {"func() int { x := 0; if V > 0 { x = 1 }; return x }()", "func() int { x := 7; if weights[0] == 0 { x = V }; return x }()", "flag(V > 0 && len(weights) > 0)"},
	"Range":           {"func() int { n := 0; for range map[int]bool{same(V): true, 0: true} { n++ }; return n }()", "func() int { x := 0; for _, v := range [2]int{V, 0} { x += v }; return x }()"},
	"Return":          {"func() int { return V }()", "func() (x int) { x = V; return }()"},
	"RunDefers":       {"func() (x int) { x = V; defer func() { x++ }(); return }()"},
	"Select":          {"func() int { c := make(chan int, 1); c <- V; select { case x := <-c: return x; default: return 7 } }()", "func() int { c := make(chan int, 1); select { case c <- V: default: }; return <-c }()"},
	"Send":            {"func() int { c := make(chan int, 1); c <- V; return <-c }()"},
	"Slice":           {"[]int{7, V}[1:][0]", "len([]int{7, 7, 7}[V:])", "len(\"abc\"[V:])", "func() int { x := [2]int{7, V}; return x[1:][0] }()"},
	"Store":           {"func() int { x := 0; p := &x; *p = V; return x }()", "func() int { x := both(V); y := &x; return y.a }()"},
	"TypeAssert":      {"func() int { x, _ := any(V).(int); return x }()", "func() int { switch x := any(V).(type) { case int: return x }; return 7 }()", "any(num(V)).(value).value()"},
	"UnOp":            {"-V", "^V", "flag(!(V > 0))", "func() int { p := addr(V); return *p }()", "func() int { c := make(chan int, 1); c <- V; return <-c }()"},
}

func (r laneSource) compare() string { return r.pick("==", "<", ">=") }

// visit returns a call of a function that loops over the slots and returns a
// number.
func (r laneSource) visit(skip string) string {
	step := r.pick("n += slots[i]", "n += slots[i]", "n += slots[i]", "n = max(n, slots[i])", "if slots[i] > n { n = slots[i] }", "n = min(n, -slots[i])",
		"if table[i] == 0 && slots[i] > 0 { n++ }", "n += table[i]", "if slots[i] > 0 { n += weights[i] }", "if slots[i] > 0 { n |= 1 << i }",
		"n = max(n, weights[i]*slots[i])", "if slots[i] > 0 { n += place[&slots[i]] }", "if &slots[i] == end { n += slots[i] }",
		"c.push(slots[i]); n = c.n", "if slots[i] > 0 { c.one() } else { c.zero() }; n = c.n", "c.add(slots[i]); n = c.n",
		"func(x int) { n = 2*n + x }(slots[i])", "func(x int) { n += x }(slots[i])", "push(&n, slots[i])", "n = enc(n, slots[i])", "n += twice(slots[i])",
		"func() { defer func() { n = 2*n + slots[i] }() }()", "b.WriteString(strconv.Itoa(slots[i])); n = len(strings.TrimLeft(b.String(), \"0\"))",
		"x := pair{slots[i], n}; n = x.a + x.b", "x := pair{slots[i], n}; n = x.a + 2*x.b", "all = append(all, slots[i]); n = all[0]", "each[i] = slots[i]; n = each[0]",
		"table[i] = slots[i]; n += table[i]", "if slots[i] > 0 { n = 1 }", "if n == 0 { n = slots[i] }", "if n == 0 && slots[i] > 0 { n = i+1 }", "for j := range i { n += slots[j] }",
		"if slots[i] > 0 { n++ }", "n = 2*n + slots[i]", "n = slots[i]",
		"if slots[i] > 0 { each[0] = 1 }; if slices.Contains(each[:], 1) { n++ }", "if slots[i] > 0 { text[0] = 'x' }; if string(text) == \"x\" { n++ }",
		"if string(text) == \"x\" { n++ }; if slots[i] > 0 { text[0] = 'x' }", "if slots[i] > 0 { text[0] = 'x' }; if slices.Contains(weights, slots[i]) { n++ }",
		"if slices.Contains(table, 1) { n += slots[i] }; table[i] = 1", "if slices.Contains(slots, 1) { n += slots[i] }",
		"if slots[i] > 0 { n = i }", "if (slots[i] > 0) != (i == 1) { n++ }", "if slots[i] > 0 && i == 0 { n++ }", "n += slots[i] * i")
	var loop string
	switch r.IntN(6) {
	case 0:
		loop = "for i := 0; i < len(slots); i++ { SKIP STEP }"
	case 1: // a captured counter
		loop = "i := 0; next := func() { i++ }; for i < len(slots) { STEP; next() }"
	case 2:
		loop = "for i := range slots { SKIP if slots[i] > 0 { break }; n++ }"
	case 3:
		loop = "func() { defer func() { _ = recover() }(); for i := range slots { SKIP if slots[i] > 0 { panic(1) }; n++ } }()"
	default:
		loop = "for i := range slots { SKIP STEP }"
	}
	loop = strings.NewReplacer("SKIP", skip, "STEP", step).Replace(loop)
	return "func() int { n := 0; var c acc; var b strings.Builder; var all []int; var each [3]int; text := make([]byte, 1); " + loop + "; _, _, _, _, _ = c, b, all, each, text; return n }()"
}

// worker returns a condition that a worker checks in one step.
func (r laneSource) worker() string {
	switch r.IntN(18) {
	case 15:
		own := r.pick("&slots[id]", "own1", "&slots["+r.index(0)+"]", "peer")
		return r.pick("place["+own+"] == 1", own+" == end", "any("+own+") == any(end)", "(ptr{"+own+"} == ptr{end})", "func() bool { _, ok := place["+own+"]; return !ok }()")
	case 16:
		return r.through("slots["+r.index(0)+"]") + " == " + r.pick("0", "1", "2")
	case 17:
		return "table[" + r.index(0) + "] " + r.compare() + " 1"
	case 14:
		return "func() bool { for i := range slots { " + r.pick("if i == int(id) { break };", "if i == int(id) { continue };", "if i != int(id) { continue };", "") +
			" if slots[i] " + r.compare() + " 0 { return " + r.pick("true", "true", "i == 1", "slots[id] > 0") + " } }; return false }()"
	case 0:
		return r.index(0) + " " + r.compare() + " " + r.index(0)
	case 1:
		return "weights[" + r.index(0) + "] == " + r.pick("0", "2", "5")
	case 2:
		return "slots[" + r.index(0) + "] " + r.compare() + " " + r.pick("0", "1")
	case 3:
		return "len(slots[" + r.index(0) + ":]) == 1"
	case 4:
		return "id == last"
	case 5:
		return "id == worker(len(slots)-" + r.pick("1", "2") + ")"
	case 6:
		return "slots[" + r.index(0) + "] " + r.compare() + " slots[" + r.index(0) + "]"
	case 7:
		return "find(slots, id)"
	case 8:
		return "heavy(weights, " + r.index(0) + ")"
	case 9:
		return "slots[id] > 0"
	case 10:
		return "first()"
	case 11:
		return "at(slots, " + r.index(0) + ") > 0"
	case 12:
		return r.visit(r.pick("if i == int(id) { continue };", "if worker(i) != id { continue };", "if worker(i) == id { break };")) + " == " + r.pick("0", "1", "2", "3", "5", "7")
	default:
		return "seen " + r.compare() + " " + r.pick("0", "1", "2")
	}
}

// reader returns what a reader keeps over a step and what it checks then. It
// looks at the position it kept, or treats all slots alike in both steps.
func (r laneSource) reader() (keep, check string) {
	i := r.IntN(r.n)
	slot := fmt.Sprintf("slots[%d]", i)
	seen := "seen == " + r.pick("0", "1", "1", "2", "4", "5")
	check = seen + " && sum(slots) " + r.pick("== 1", "== 1", "> 2", "< 2")
	switch r.IntN(15) {
	case 9, 10, 11:
		return r.counter()
	case 0:
		return slot, seen + fmt.Sprintf(" && slots[%d] == 0", (i+1)%r.n)
	case 1:
		keep = fmt.Sprintf("at(slots, %d)", i)
	case 2:
		keep = "func() int { x := 0; if " + slot + " > 0 { x = 1 }; return x }()"
	case 3:
		keep = fmt.Sprintf("func() int { x, i := 0, 0; next := func() { i++ }; for i < n { if i == %d { x = slots[i] }; next() }; return x }()", i)
	case 4:
		keep = "sum(slots)"
	case 5, 6:
		// A snapshot keeps the positions.
		all := "slots[0], slots[1]"
		if r.n == 3 {
			all += ", slots[2]"
		}
		keep = r.pick(fmt.Sprintf("[%d]int{%s}[%d]", r.n, all, i), fmt.Sprintf("[]int{%s}[%d]", all, i), "len(strings.TrimLeft(fmt.Sprint("+all+"), \"0 \"))",
			r.refs(), r.refs(), "len(strings.TrimLeft(fmt.Sprintf(\"%d%d\", slots[0], slots[1]), \"0\"))", fmt.Sprintf("slices.Clone(slots)[%d]", i),
			fmt.Sprintf("append([]int{}, slots...)[%d]", i), "head("+all+")", "two2("+slot+", 7).a", "enc(enc(0, slots[1]), slots[0])")
	case 7:
		keep = r.through(slot)
	case 8:
		keep = r.through(r.pick("sum(slots)", r.visit("")))
	default:
		keep = r.visit("")
	}
	return keep, check
}

// counter returns a step that moves a number in shared memory, and a check of
// the slot that the number selects, or one that treats all slots alike.
func (r laneSource) counter() (keep, check string) {
	turn := r.pick("turn", "turn", "(turn+1)%n", "(n-1-turn)", "max(turn, 0)")
	read := r.pick("slots[T]", "slots[T:][0]", "at(slots, T)", "slices.Clone(slots)[T]", "func() int { p := &slots[0]; if T > 0 { p = &slots[n-1] }; return *p }()",
		"func() int { switch T { case 0: return slots[0] }; return slots[n-1] }()", "func() int { x := 0; for i := range slots { if i "+r.compare()+" T { x += slots[i] } }; return x }()",
		"func() int { x := 0; for i := range slots { if weights[i] == T { x += slots[i] } }; return x }()", "func() int { x := 0; for i, v := range slots { x += v * (i + T) }; return x }()",
		"func() int { x, k := 0, T; for i := range slots { k--; if k == 0 { x = slots[i] } }; return x }()",
		"sum(slots[:T])", "sum(slots)", "func() int { x := 0; for i := range slots { if slots[i] <= T { x++ } }; return x }()")
	keep = "func() int { turn = " + r.pick("(turn+1)%n", "(turn+1)%n", "n-1", "done%n", "a.Choose(\"turn\", 2)") + "; return 0 }()"
	return keep, "seen == 0 && " + strings.ReplaceAll(read, "T", turn) + " == " + r.pick("0", "1", "1", "2") + " && sum(slots) == " + r.pick("1", "2", "3")
}

// invariants registers a condition in a loop. Most of the loops register it
// once for each slot.
func (r laneSource) invariants() string {
	loop := r.pick("i := range slots", "i := range slots", "i := range slots", "i := range n - 1", "_, i := range []int{0, 1, n - 1}", "i := 1; i < n; i++")
	extra := r.pick("", "", "p := &slots[i]; ", "k := i; ", "w := weights[i]; ", "k := (i + 1) % n; ", "p := &slots[n-1-i]; ", "w := 2; ")
	use := "slots[i]"
	switch {
	case strings.HasPrefix(extra, "p"):
		use = r.pick("*p", "(*p + slots[i])")
	case strings.HasPrefix(extra, "k"):
		use = r.pick("slots[k]", "slots[i]*(1+slots[k])")
	case strings.HasPrefix(extra, "w"):
		use = r.pick("slots[i]*w", "(slots[i] + w)")
	}
	cond := use + r.pick(" < 2", " < 1", " != 2", " < i+1", " < 9") + r.pick("", " || sum(slots) != 1", " || sum(slots) != 2", " || i > 0")
	return "for " + loop + " { " + extra + "s.Invariant(func() bool { return " + cond + " }) }"
}

// bound returns code that writes to one field of a limits, see boundProgram, and
// the type and the text of a bound that reads one. They can be the same field.
func (r laneSource) bound() (write, typ, load string) {
	fields := []string{"pad", "in.pad", "in.n", "in.n", "list[0]", "list[1]", "e.n", "k"}
	field := fields[r.IntN(len(fields))]
	typ = "int64"
	if field == "k" {
		typ = "code"
	}
	load = r.pick("c."+field, "cp."+field, "*func() *"+typ+" { return &c."+field+" }()")
	if r.IntN(3) == 0 {
		field, _, _ = strings.Cut(fields[r.IntN(len(fields))], "[")
	}
	owner := r.pick("c", "cp", "m[0]", "m[0]", "m[0]", "func() *limits { return m[0] }()", "(*limits2)(m[0])")
	ptr := "&" + owner + "." + field
	switch top, _, _ := strings.Cut(field, "."); {
	case field == "k":
		write = r.pick("*P = 0", "put(P, 0)", "errors.As(code(0), P)", "errors.As(fmt.Errorf(\"%w\", code(0)), P)", "func(x any) { errors.As(code(0), x) }(P)")
	case field == "list":
		write = r.pick("*P = [2]int64{}", "copy((*P)[:], zero)", "copy((*P)[1:], zero)", "clear((*P)[:])", "_ = append((*P)[:1], 0)", "_ = append((*P)[:0], zero...)",
			"for i := range *P { (*P)[i] = 0 }", "fill((*P)[:], 0)", "x := (*P)[:]; x[1] = 0")
	case r.IntN(4) == 0 && top != field:
		write = strings.ReplaceAll(r.pick("O.in = inner{}", "*(*inner2)(&O.in) = inner2{}", "O.e = &lowered{}", "*O.e = lowered{}", "errors.As(&lowered{}, &O.e)"), "O", owner)
	default:
		write = r.pick("*P = 0", "(*P)--", "set(P)", "put(P, 0)", "*(*num64)(P) = 0", "x := P; *x = 0", "for _, x := range []*int64{P} { *x = 0 }",
			"atomic.AddInt64(P, -1)", "atomic.StoreInt64(P, 0)", "atomic.SwapInt64(P, 0)", "atomic.CompareAndSwapInt64(P, 1, 0)", "atomic.AndInt64(P, 0)")
	}
	if r.IntN(12) == 0 {
		write = "*m[0] = limits{e: &lowered{}}"
	}
	around := r.pick("W", "W", "func() { W }()", "func() { defer func() { W }() }()", "for range 1 { W }", "if len(slots) > 0 { W }", "f := func() { W }; f()",
		"var once sync.Once; once.Do(func() { W })", "done := make(chan bool); go func() { W; close(done) }(); <-done")
	return strings.ReplaceAll(around, "W", strings.ReplaceAll(write, "P", ptr)), typ, load
}

// refs returns a call of a function that puts references to the slots together
// and follows them in order.
func (r laneSource) refs() string {
	list := func(typ, elem string) string {
		order := []int{0, 1, 2}[:r.n]
		if r.IntN(3) == 0 {
			slices.Reverse(order)
		}
		var elems []string
		for _, i := range order {
			elems = append(elems, strings.ReplaceAll(elem, "I", strconv.Itoa(i)))
		}
		return typ + "{" + strings.Join(elems, ", ") + "}"
	}
	k := r.IntN(7)
	all := []string{list("[]*int", "&slots[I]"), list("[...]*int", "&slots[I]"), list("[]ptr", "{&slots[I]}"), list("[][]int", "slots[I:I+1]"),
		list("[]func() int", "func() int { return slots[I] }"), list("map[int]*int", "I: &slots[I]"), list("[]func() *int", "func() *int { return &slots[I] }")}[k]
	use := []string{"*q", "*q", "*q.p", "q[0]", "q()", "*q", "*q()"}[k]
	step := strings.ReplaceAll(r.pick("n = 2*n + V", "n = 2*n + V", "n += V", "n = max(n, V)", "if V > 0 { n = i+1 }", "if V > 0 && i == 1 { n++ }"), "V", use)
	get := r.pick("all := "+all, "get := func() TYPE { return "+all+" }; all := get()", "all := "+all+"; same := all; all = same", "all := "+all+"; f := func() TYPE { return all }; all = f()")
	get = strings.ReplaceAll(get, "TYPE", strings.Replace([]string{"[]*int", "[...]*int", "[]ptr", "[][]int", "[]func() int", "map[int]*int", "[]func() *int"}[k], "...", strconv.Itoa(r.n), 1))
	return "func() int { n := 0; " + get + "; for i := range len(all) { q := all[i]; " + step + "; _, _ = i, q }; return n }()"
}

// fair returns a condition that is false for every worker and that symmetry
// has to accept.
func (r laneSource) fair() string {
	own := r.pick("int(id)", "a.Index()", "int(own())", "func(i int) int { return i }(int(id))", fmt.Sprintf("(int(id)+%d)%%%d", r.n, r.n))
	switch r.IntN(8) {
	case 6:
		return "false"
	case 7:
		return "func() bool { for i := range slots { if i != " + own + " && slots[i] > 1 { return true } }; return false }()"
	case 0:
		return own + " >= len(slots)"
	case 1:
		return "a.Index() != " + own
	case 2:
		return "slots[" + own + "] > 1"
	case 3:
		return "at(slots, " + own + ") < 1"
	case 4:
		return "slots[" + own + " : " + own + "+1 : " + own + "+1][0] < 1"
	default:
		return "func() int { n := 0; for i := range slots { if i != " + own + " { n += slots[i] } }; return n }() > 2"
	}
}

func (r laneSource) scenario(i int) string {
	keep, check := "0", r.worker()
	if r.IntN(3) == 0 {
		check = "(" + check + ") " + r.pick("&&", "||") + " (" + r.worker() + ")"
	}
	if strings.Contains(check, "seen") {
		keep = r.pick("slots[id]", "at(slots, "+r.index(0)+")", "sum(slots)", r.visit("if i == int(id) { continue };"))
	}
	seen, later := "0", "seen > 0"
	switch r.IntN(4) {
	case 0:
		keep, check = "0", "false"
		seen, later = r.reader()
	case 1:
		keep, check = "slots[id]", "seen > 1 || "+r.fair()
		seen, later = "sum(slots)", "seen > 3"
	}
	loss := r.pick("panic(\"asymmetric\")", "panic(\"asymmetric\")", "panic(\"asymmetric\")", "panic(\"asymmetric\")", "panic(\"asymmetric\")", "a.Fatal(\"asymmetric\")", "a.Fatalf(\"asymmetric %d\", id)", "a.Fatal(\"asymmetric\", int(id))",
		"panic(fmt.Sprintf(\"asymmetric %d\", a.Index()))", "panic(fmt.Errorf(\"asymmetric %d\", id))", "panic(errors.New(fmt.Sprint(\"asymmetric\", int(id))))")
	invariants := ""
	if r.IntN(6) == 0 {
		keep, check, seen, later, invariants = "0", "false", "0", "seen < 0", r.invariants()
	}
	return fmt.Sprintf(laneScenario, i, r.n, r.IntN(2), keep, check, loss, seen, later, invariants)
}

// through passes a number through random code.
func (r laneSource) through(v string) string {
	for range 1 + r.IntN(3) {
		kinds := slices.Sorted(maps.Keys(laneThrough))
		code := laneThrough[kinds[r.IntN(len(kinds))]]
		if v = passThrough(r.pick(code...), v); len(v) > 2000 {
			break
		}
	}
	return v
}

func passThrough(code, v string) string {
	return "(" + placeholder.ReplaceAllLiteralString(code, v) + ")"
}

var placeholder = regexp.MustCompile(`\bV\b`)

const laneScenario = `
func s%d(s *schedtest.Scenario) {
	var mu sync.Mutex
	const n = %d
	slots, table, weights, last := make([]int, n), make([]int, n), []int{0, 2, 5}, worker(n-1)
	place, end := map[*int]int{&slots[0]: 0, &slots[1]: 1, &slots[n-1]: 2}, &slots[n-1]
	done, turn := 0, 0
	for id := range worker(n) {
		own := func() worker { return id }
		peer, own1 := &slots[(id+1)%%n], &slots[id]
		first := func() bool { return id == 0 }
		s.Go("worker", func(a *schedtest.Actor) {
			mu.Lock()
			done++
			order := done
			slots[id]++
			turn = (turn + %d) %% n
			seen := %s
			mu.Unlock()
			a.Step("pause")
			if (%s) && order == 1 {
				%s
			}
			_ = seen
		})
		_, _, _, _ = own, first, peer, own1
	}
	s.Go("reader", func(a *schedtest.Actor) {
		mu.Lock()
		seen := %s
		mu.Unlock()
		a.Step("pause")
		mu.Lock()
		if %s {
			panic("asymmetric")
		}
		mu.Unlock()
	})
	_, _, _, _, _ = weights, last, table, place, end
	%s
	schedtest.Lanes(s, 0, slots)
	schedtest.Lanes(s, 0, table)
}
`

// laneInstruction is a program whose worker or reader passes a slot through
// code. It fails only if one certain slot was set first.
const laneInstruction = `
func s%d(s *schedtest.Scenario) {
	var mu sync.Mutex
	slots, weights := make([]int, 3), []int{0, 2, 5}
	done := 0
	for id := range worker(3) {
		s.Go("worker", func(a *schedtest.Actor) {
			mu.Lock()
			done++
			order := done
			slots[id]++
			mu.Unlock()
			a.Step("pause")
			mu.Lock()
			if %s && order == 1 {
				panic("asymmetric")
			}
			mu.Unlock()
		})
	}
	s.Go("reader", func(a *schedtest.Actor) {
		mu.Lock()
		seen := %s
		mu.Unlock()
		a.Step("pause")
		mu.Lock()
		if %s && sum(slots) == 1 {
			panic("asymmetric")
		}
		mu.Unlock()
	})
	_ = weights
	schedtest.Lanes(s, 0, slots)
}
`

// laneSteps lists operations that can end a step, after what they need.
var laneSteps = [][2]string{
	{"", "a.Step(\"step\")"},
	{"", "a.Choose(\"step\", 2)"},
	{"c := make(chan int)", "close(c)"},
	{"c := make(chan int)", "func() { defer close(c) }()"},
	{"c := make(chan int, 1)", "c <- 1"},
	{"c := make(chan int, 1); c <- 1", "<-c"},
	{"c := make(chan int, 1)", "select { case c <- 1: default: }"},
	{"c := make(chan int, 1)", "select { case <-c: default: }"},
	{"c := make(chan int)", "go func() { close(c) }()"},
	{"", "runtime.Gosched()"},
	{"var l sync.Mutex", "l.Lock()"},
	{"var l sync.Mutex; l.Lock()", "l.Unlock()"},
	{"var l sync.Mutex; f := l.Lock", "f()"},
	{"var l sync.Mutex", "l.TryLock()"},
	{"var l sync.Mutex; l.Lock()", "func() { defer l.Unlock() }()"},
	{"var l sync.RWMutex", "l.Lock()"},
	{"var l sync.RWMutex; l.Lock()", "l.Unlock()"},
	{"var l sync.RWMutex", "l.RLock()"},
	{"var l sync.RWMutex; l.RLock()", "l.RUnlock()"},
	{"var l sync.RWMutex", "l.TryRLock()"},
	{"var g sync.WaitGroup", "g.Add(1)"},
	{"var g sync.WaitGroup; g.Add(1)", "g.Done()"},
	{"var g sync.WaitGroup", "g.Wait()"},
	{"var g sync.WaitGroup", "g.Go(func() {})"},
	{"var o sync.Once", "o.Do(func() {})"},
	{"var l sync.Mutex; o := sync.NewCond(&l)", "o.Signal()"},
	{"var l sync.Mutex; o := sync.NewCond(&l)", "o.Broadcast()"},
	{"var x atomic.Int64", "x.Load()"},
	{"var x atomic.Int64", "x.Store(1)"},
	{"var x atomic.Int64", "x.Add(1)"},
	{"var x atomic.Int64", "x.CompareAndSwap(0, 1)"},
	{"var x int64", "atomic.AddInt64(&x, 1)"},
	{"var x atomic.Value", "x.Store(1)"},
	{"_, stop := context.WithCancel(context.Background())", "stop()"},
	{"ctx, stop := context.WithCancel(context.Background()); defer stop()", "ctx.Err()"},
	{"ctx, stop := context.WithCancel(context.Background()); defer stop()", "context.AfterFunc(ctx, func() {})"},
	{"", "_, stop := context.WithTimeout(context.Background(), time.Second); defer stop()"},
	{"t := time.NewTimer(time.Second)", "t.Stop()"},
	{"t := time.NewTimer(time.Second)", "t.Reset(time.Second)"},
	{"t := time.NewTicker(time.Second)", "t.Stop()"},
	{"", "time.Sleep(time.Second)"},
	{"", "time.AfterFunc(time.Second, func() {})"},
	{"", "time.Now()"},
	{"var l sync.Mutex", "_ = fmt.Sprintf(\"%v\", locks{&l})"},
	{"var l sync.Mutex", "_ = fmt.Sprintln(locks{&l})"},
	{"var l sync.Mutex", "_ = errors.Is(locks{&l}, errors.New(\"\"))"},
}

// laneStep is a program whose reader keeps the value of a slot while an
// operation runs. It fails only if one certain slot was set first and another
// one during the operation.
const laneStep = `
func s%d(s *schedtest.Scenario) {
	slots := make([]int, 3)
	for id := range worker(3) {
		s.Go("worker", func(a *schedtest.Actor) { a.Step("set"); slots[id]++ })
	}
	s.Go("reader", func(a *schedtest.Actor) {
		var acted atomic.Int64
		%s
		acted.Add(1)
		last, before := slots[2], sum(slots)
		%s
		if last == 1 && before == 1 && sum(slots) == 2 {
			panic("asymmetric")
		}
	})
	schedtest.Lanes(s, 0, slots)
}
`

//go:embed search_result_test.go
var searchResultSource string

const laneSources = `package probe

import (
	"context"
	"errors"
	"fmt"
	"math/bits"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"github.com/loov/schedtest"
)

var (
	_ unsafe.Pointer
	_ = context.Background
	_ = errors.New
	_ = fmt.Sprint
	_ = bits.Len
	_ = runtime.Gosched
	_ = slices.Contains[[]int]
	_ = strconv.Itoa
	_ atomic.Int64
	_ time.Duration
)

type worker int
type num int
type ints []int
type value interface{ value() int }
type ptr struct{ p *int }
type acc struct{ n int }
type pair struct{ a, b int }
type outer struct {
	n int
	p pair
}

func (n num) value() int        { return int(n) }
func addr(v int) *int            { return &v }
func same(v int) int             { return v }
func head(v ...int) int         { return v[0] }
func second(a, b int) (x int)    { _, x = two(a, b); return x }
func two(a, b int) (int, int)    { return a, b }
func both(v int) pair            { return pair{v, 7} }
func nested(v int) outer         { return outer{7, pair{7, v}} }
func array(v int) [2]int         { return [2]int{v, 7} }
func call(f func() int) int      { return f() }
func enc(a, b int) int          { return 2*a + b }
func twice(v int) int            { return 2 * v }
func push(p *int, v int)         { *p = 2**p + v }
func two2(a, b int) *pair        { return &pair{a, b} }
func (c *acc) push(v int)        { c.n = 2*c.n + v }
func (c *acc) add(v int)         { c.n += v }
func (c *acc) one()              { c.n = 2*c.n + 1 }
func (c *acc) zero()             { c.n = 2 * c.n }

// locks takes steps when fmt or errors call its methods.
type locks struct{ l *sync.Mutex }

func (e locks) Error() string { e.l.Lock(); e.l.Unlock(); return "" }
func (e locks) Is(error) bool { return e.Error() != "" }

func flag(b bool) int {
	if b {
		return 1
	}
	return 0
}

func clamp(i int) int            { return min(i, 2) }
func heavy(w []int, i int) bool  { return w[i] == 2 }
func at(slots []int, i int) int  { return slots[i] }
func sum(slots []int) (n int) {
	for _, v := range slots {
		n += v
	}
	return n
}
func find(slots []int, id worker) bool {
	for i := range slots {
		if worker(i) == id && i == len(slots)-1 {
			return true
		}
	}
	return false
}

func TestSources(t *testing.T) { schedtest.RunWithVariants(t,[]schedtest.ModelConfig{config},checkSources) }
func checkSources(t *testing.T) {
	correct, accepted, failing, ordered, dropped := 0, 0, 0, 0, 0
	for i, setup := range all() {
		m, err := config.Compile(setup)
		if err != nil {
			t.Error(i, err)
			continue
		}
		want, full := m.Explore(schedtest.Options{})
		if requireFormatRefusal {
			if limitation, ok := errors.AsType[schedtest.Limitation](full); !ok || !strings.Contains(string(limitation), "unsupported fmt operand of type ") {
				t.Errorf("program %d: expected an unsupported fmt operand, got %v", i, full)
			}
			continue
		}
		if e := checkSearch(m, want, full, full); e != nil {
			t.Errorf("program %d: full search: %v", i, e)
			continue
		}
		got, err := m.Explore(schedtest.Options{Symmetry: true})
		refused := err != nil && m.Canonical == nil && got == (schedtest.Stats{})
		if !refused {
			if e := checkSearch(m, got, err, full); e != nil {
				t.Errorf("program %d: symmetry: %v", i, e)
			}
		}
		if got.SymmetryDropped != "" {
			dropped++
		}
		if got.SymmetryDropped != "" && full == nil {
			t.Errorf("program %d: %s, full search %v", i, got.SymmetryDropped, full)
		}
		order, oerr := m.Explore(schedtest.Options{Symmetry: true, Reduction: schedtest.ReductionPartialOrder})
		unavailable := oerr != nil && order == (schedtest.Stats{}) && (m.Canonical == nil || strings.HasPrefix(oerr.Error(), "schedtest: partial order with symmetry requires "))
		if !unavailable {
			ordered++
			if e := checkSearch(m, order, oerr, full); e != nil {
				t.Errorf("program %d: partial order: %v", i, e)
			}
			if order.SymmetryDropped != "" && full == nil {
				t.Errorf("program %d: partial order %v %s\nfull search: %v", i, oerr, order.SymmetryDropped, full)
			}
		}
		if refused && full == nil {
			t.Log(i, err) // correct but refused
		}
		switch {
		case full != nil:
			failing++
		case !refused && got.States < want.States:
			accepted++
			correct++
		default:
			t.Log(i, m.Explain(schedtest.Options{Symmetry: true}))
			correct++
		}
	}
	t.Logf("%d fail, %d pass, symmetry reduces %d and stops in %d, partial order runs %d", failing, correct, accepted, dropped, ordered)
}
`

// laneSourceRuns is the number of programs that TestLaneSources writes, and
// laneSourceFloor how many of them symmetry has to reduce.
var laneSourceRuns, laneSourceFloor = 300, 85

// TestLaneSources writes programs with random uses of the index and of what a
// reader keeps. Symmetry has to find every failure that the full search finds,
// or be unavailable. It also has to reduce enough of the correct programs, so
// that refusing more is no way to pass.
func TestLaneSources(t *testing.T) {
	r := laneSource{rand.New(rand.NewPCG(1, 2)), 3}
	var programs []string
	for i := range laneSourceRuns {
		r.n = 2 + min(r.IntN(3), 1)
		programs = append(programs, r.scenario(i))
	}
	if n := testLaneSources(t, programs, schedtest.ModelConfig{}); n[2] < laneSourceFloor {
		t.Errorf("symmetry reduces %d programs, want at least %d", n[2], laneSourceFloor)
	}
}

// TestLaneBounds writes programs that loop up to a bound and that change a field
// like it.
func TestLaneBounds(t *testing.T) {
	r := laneSource{rand.New(rand.NewPCG(5, 6)), 3}
	var programs []string
	for i := range laneSourceRuns {
		write, typ, load := r.bound()
		programs = append(programs, fmt.Sprintf(boundProgram, i, write, typ, load))
	}
	programs[0] = boundHelpers + programs[0]
	if n := testLaneSources(t, programs, schedtest.ModelConfig{}); n[0] < laneSourceRuns/2 || n[2] < laneSourceRuns/5 || n[3] > 0 {
		t.Errorf("%d programs fail, symmetry reduces %d of %d, and the scan accepts %d that it should not", n[0], n[2], n[1], n[3])
	}
}

// TestLaneInstructions passes the value of a slot through every kind of
// instruction. Symmetry has to find what a worker or a reader does with it, or
// be unavailable, and it may not take the sum of the slots for such a value.
func TestLaneInstructions(t *testing.T) {
	kinds := instructionKinds(t)
	var programs []string
	add := func(worker, reader, check string) {
		programs = append(programs, fmt.Sprintf(laneInstruction, len(programs), worker, reader, check))
	}
	for _, kind := range slices.Sorted(maps.Keys(kinds)) {
		if len(laneThrough[kind]) == 0 {
			t.Errorf("no program for ssa.%s", kind)
		}
		for _, code := range laneThrough[kind] {
			of := func(v string) string { return passThrough(code, v) }
			kept := "seen == " + of("1") + " && seen != " + of("0")
			add("false", of("slots[2]"), kept)
			add(of("slots[2]")+" == "+of("1")+" && "+of("0")+" != "+of("1"), "0", "seen > 0")
			add("false", of("sum(slots)"), kept+" && sum(slots) > 3")
		}
	}
	n := testLaneSources(t, programs, schedtest.ModelConfig{})
	if n[0] < len(programs)/2 {
		t.Errorf("%d of %d programs fail, want half", n[0], len(programs))
	}
	t.Logf("symmetry reduces %d of %d correct programs", n[2], n[1])
}

// instructionKinds returns the kinds of instructions that managed frames execute.
func instructionKinds(t *testing.T) map[string]bool {
	t.Helper()
	kinds := map[string]bool{}
	for _, name := range []string{"../../model_exec.go", "../compiler/general.go", "../../model_channel.go"} {
		collectInstructions(t, kinds, name, nil)
	}
	for _, name := range []string{"Const", "Function", "Global", "Type"} {
		delete(kinds, name) // not instructions
	}
	return kinds
}

func collectInstructions(t *testing.T, kinds map[string]bool, name string, src any) {
	t.Helper()
	fs := token.NewFileSet()
	file, err := parser.ParseFile(fs, name, src, 0)
	if err != nil {
		t.Fatal(err)
	}
	// Each file refers to declarations in other files. Resolve only the
	// case types and tolerate unrelated errors from the missing files.
	info := types.Info{Types: map[ast.Expr]types.TypeAndValue{}}
	cfg := types.Config{Importer: corpusImporter(), Error: func(error) {}}
	_, _ = cfg.Check(file.Name.Name, fs, []*ast.File{file}, &info)
	found := false
	for c := range ast.Preorder(file) {
		clause, ok := c.(*ast.CaseClause)
		if !ok {
			continue
		}
		for _, x := range clause.List {
			ptr, ok := info.TypeOf(x).(*types.Pointer)
			if !ok {
				continue
			}
			named, ok := types.Unalias(ptr.Elem()).(*types.Named)
			if ok && named.Obj().Pkg() != nil && named.Obj().Pkg().Path() == "golang.org/x/tools/go/ssa" {
				kinds[named.Obj().Name()] = true
				found = true
			}
		}
	}
	if !found {
		t.Fatalf("%s: no SSA cases found", name)
	}
}

func TestInstructionKinds(t *testing.T) {
	kinds := map[string]bool{}
	collectInstructions(t, kinds, "alias.go", `package alias
 import ir "golang.org/x/tools/go/ssa"
 import ssa "go/ast"
 func execute(v any){
  switch v.(type) {
  case *ir.UnOp:
  case *ssa.File:
  }
 }
 `)
	if !maps.Equal(kinds, map[string]bool{"UnOp": true}) {
		t.Fatalf("instructions: %v", kinds)
	}
}

// TestLaneSteps keeps the value of a slot over every operation that can end a
// step.
func TestLaneSteps(t *testing.T) {
	var programs []string
	for i, op := range laneSteps {
		programs = append(programs, fmt.Sprintf(laneStep, i, op[0], op[1]))
	}
	n := testLaneSources(t, programs, schedtest.ModelConfig{})
	t.Logf("%d of %d programs fail", n[0], len(programs))
}

// raced reports whether the race detector is on. Tests leave out long searches
// with one worker then, since these cannot race.
func raced() bool {
	info, ok := debug.ReadBuildInfo()
	return ok && slices.Contains(info.Settings, debug.BuildSetting{Key: "-race", Value: "true"})
}

// testLaneSources compares symmetry with the full search. It returns how many
// programs fail and pass, how many of the latter symmetry reduces, and how many
// the scan accepts although laneChecker then finds two lanes that differ.
func testLaneSources(t *testing.T, programs []string, config schedtest.ModelConfig) [4]int {
	t.Helper()
	return testLanePrograms(t, programs, config, false)
}

func testLanePrograms(t *testing.T, programs []string, config schedtest.ModelConfig, requireFormatRefusal bool) (n [4]int) {
	t.Helper()
	if raced() {
		t.Skip("the programs run in a process without the race detector")
	}
	src, list := laneSources+strings.Join(programs, ""), "\nfunc all() []func(*schedtest.Scenario) {\nreturn []func(*schedtest.Scenario){\n"
	for i := range programs {
		list += fmt.Sprintf("s%d,\n", i)
	}
	src += list + fmt.Sprintf("}\n}\n\nvar config = %#v\nvar requireFormatRefusal = %t\n", config, requireFormatRefusal)
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	sums, err := os.ReadFile("../../go.sum")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	mod := fmt.Sprintf("module probe\n\ngo 1.26.0\nrequire github.com/loov/schedtest v0.0.0\nreplace github.com/loov/schedtest => %q\n", root)
	// Pool configuration names the package as well as the variable.
	// Keep every generated file in probe, including the shared checks.
	checks, ok := strings.CutPrefix(searchResultSource, "package modeltest\n")
	if !ok {
		t.Fatal("expected a modeltest package clause in search_result_test.go")
	}
	for path, data := range map[string]string{"go.mod": mod, "go.sum": string(sums), "probe_test.go": src, "search_result_test.go": "package probe\n" + checks} {
		if err := os.WriteFile(filepath.Join(dir, path), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("go", "test", "-mod=mod", "-vet=off", "-count=1", "-v", ".")
	cmd.Dir = dir
	cmd.Env = moduleEnv(cmd)
	data, err := cmd.CombinedOutput()
	if err != nil {
		for _, m := range regexp.MustCompile(`program (\d+):`).FindAllSubmatch(data, 3) {
			_, body, _ := strings.Cut(src, fmt.Sprintf("func s%s(", m[1]))
			body, _, _ = strings.Cut(body, "\n}\n")
			t.Logf("func s%s(%s\n}", m[1], body)
		}
		t.Fatalf("%v\n%s", err, data)
	}
	found := regexp.MustCompile(`(\d+) fail, (\d+) pass, symmetry reduces (\d+) and stops in (\d+)`).FindSubmatch(data)
	if found == nil {
		t.Fatalf("no result:\n%s", data)
	}
	for i := range n {
		n[i], _ = strconv.Atoi(string(found[i+1]))
	}
	t.Logf("%s", data)
	return n
}
