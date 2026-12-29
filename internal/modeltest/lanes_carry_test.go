package modeltest

import (
	"fmt"
	"maps"
	"math/rand/v2"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

// carried lists values that lead to the slot K, with their type and how to get
// a number from the slot through them.
var carried = [][3]string{
	{"*slot", "&slots[K]", "(V).n"},
	{"*slot", "&slots[K]", "(V).row[2]"},
	{"*int", "&slots[K].n", "*(V)"},
	{"*int", "&slots[K].row[2]", "*(V)"},
	{"*[3]int", "&slots[K].row", "(V)[2]"},
	{"[]int", "slots[K].row[:]", "(V)[2]"},
	{"[]slot", "slots[K:K+1:K+1]", "(V)[0].n"},
	{"chan int", "slots[K].c", "len(V)"},
	{"map[string]int", "slots[K].m", "(V)[\"x\"]"},
	{"getter", "getter(&slots[K])", "(V).val()"},
	{"job", "job{&slots[K], 1}", "(V).p.n"},
	{"[2]*slot", "[2]*slot{1: &slots[K]}", "(V)[1].n"},
	{"int", "slots[K].n", "(V)"},
}

// carriedAll lists values that lead to all slots, and how to get a number from
// them that depends on the order of the slots.
var carriedAll = [][3]string{
	{"[]slot", "slots", "(V)[K].n"},
	{"[]slot", "slots[:]", "flag(fmt.Sprint(marks(V)[K]) == \"1\")"},
	{"[]byte", "bytes", "flag(string(V) == \"001\")"},
	{"[]byte", "bytes", "flag(string(append([]byte(\"x\"), (V)...)) == \"x001\")"},
	{"[]byte", "bytes", "flag(string(append((V)[:0:0], (V)...)) == \"001\")"},
	{"[]byte", "bytes", "func() int { x := make([]byte, 3); copy(x, V); return flag(string(x) == \"001\") }()"},
	{"[]byte", "bytes", "func() int { var b strings.Builder; b.Write(V); return flag(b.String() == \"001\") }()"},
	{"[]byte", "bytes", "flag(fmt.Sprint(string(V)) == \"001\")"},
	{"[]byte", "bytes", "flag(fmt.Sprintf(\"%s\", string(V)) == \"001\")"},
	{"[]string", "words", "flag(strings.Join(V, \",\") == \"0,0,1\")"},
	{"[]string", "words", "flag(strings.Join((V)[1:], \"\") == \"01\")"},
	{"[]string", "words", "flag(fmt.Sprint(strings.Join(V, \" \")) == \"0 0 1\")"},
}

// carriedOrder lists numbers that depend on the order of the slots because a
// loop uses its counter twice, or a map tells the slots apart. The first part
// runs during setup.
var carriedOrder = [][2]string{
	{"", "func() int { for i := range slots { if slots[i].row[i] > 0 { return 1 } }; return 0 }()"},
	{"", "func() int { n := 0; for i := range slots { n += slots[i].row[i] }; return n }()"},
	{"", "func() int { n := 0; for i := range slots { p := &slots[i]; n += p.row[i] }; return n }()"},
	{"", "func() int { n := 0; for i := range slots { p := &slots[i].row; n += p[i] }; return n }()"},
	{"", "func() int { n := 0; for i := range slots { r := slots[i].row[:]; n += r[i] }; return n }()"},
	{"", "func() int { n := 0; for i := range slots { r := slots[i].row; n += r[i] }; return n }()"},
	{"", "func() int { n := 0; for i := range slots { r := slots[i].row[i:]; n += r[0] }; return n }()"},
	{"", "func() int { n := 0; for i := range slots { k := i; n += slots[i].row[k] }; return n }()"},
	{"", "func() int { n := 0; for i := range slots { n += cell(&slots[i], i) }; return n }()"},
	{"", "func() int { n := 0; for i := range slots { n += func() int { return slots[i].row[i] }() }; return n }()"},
	{"", "func() int { n := 0; for i := range slots { n += slots[i].n * bytesAt[i] }; return n }()"},
	{"", "func() int { n := 0; for i := range slots { if slots[i].n > 0 { n += int(\"001\"[i] - '0') } }; return n }()"},
	{"", "func() int { n := 0; for i := range slots { if slots[i].n > 0 { n += flag(words[i][0] == \"001\"[i]) * flag(i == 2) } }; return n }()"},
	{"", "func() int { n := 0; for i := range slots { for j := range slots { n += slots[j].row[i] * flag(i == j) } }; return n }()"},
	{"", "func() int { n := 0; for i := range slots { slots[i].row[i] += slots[i].n }; for i := range slots { n = max(n, slots[i].row[2]) }; for i := range slots { slots[i].row[i] -= slots[i].n }; return flag(n == 2) }()"},
	{"byField := map[*int]int{&slots[2].n: 1}", "func() int { n := 0; for i := range slots { n += slots[i].n * byField[&slots[i].n] }; return n }()"},
	{"bySlot := map[*slot]int{&slots[2]: 1}", "func() int { n := 0; for i := range slots { n += slots[i].n * bySlot[&slots[i]] }; return n }()"},
	{"byChan := map[chan int]int{slots[2].c: 1}", "func() int { n := 0; for i := range slots { n += slots[i].n * byChan[slots[i].c] }; return n }()"},
	{"", "func() int { m := map[chan int]int{slots[2].c: 1}; n := 0; for i := range slots { n += slots[i].n * m[slots[i].c] }; return n }()"},
	{"", "func() int { m, n := map[*[3]int]int{}, 0; for i := range slots { m[&slots[i].row] = i / 2 }; for i := range slots { n += slots[i].n * m[&slots[i].row] }; return n }()"},
}

// carriedThrough passes a value V of any type T through an instruction, a
// container or a call. H is a variable of the program that another actor can
// use, with the type that comes first.
var carriedThrough = [][2]string{
	{"", "V"},
	{"", "sole[T]{V}.v"},
	{"", "with[T]{V, 1}.v"},
	{"", "deep[T]{1, with[T]{V, 1}}.p.v"},
	{"", "newOne(V).v"},
	{"", "newTwo(V).v"},
	{"", "newRef(V).v"},
	{"", "[1]T{V}[0]"},
	{"", "[2]T{1: V}[1]"},
	{"", "pairOf(V)[1]"},
	{"", "[]T{V}[0]"},
	{"", "append([]T(nil), V)[0]"},
	{"", "append([]T{V}, V)[1]"},
	{"", "func() T { x := make([]T, 1); copy(x, []T{V}); return x[0] }()"},
	{"", "slices.Clone([]T{V})[0]"},
	{"", "map[int]T{1: V}[1]"},
	{"", "func() T { x, _ := map[int]sole[T]{1: {V}}[1]; return x.v }()"},
	{"", "func() (x T) { for _, x = range map[int]T{1: V} { }; return x }()"},
	{"", "func() T { c := make(chan T, 1); c <- V; return <-c }()"},
	{"", "func() T { c := make(chan with[T], 1); c <- with[T]{V, 1}; x, _ := <-c; return x.v }()"},
	{"", "func() T { c := make(chan T, 1); select { case c <- V: default: }; select { case x := <-c: return x } }()"},
	{"", "any(V).(T)"},
	{"", "func() T { x, _ := any(V).(T); return x }()"},
	{"", "any(sole[T]{V}).(sole[T]).v"},
	{"", "any(with[T]{V, 1}).(with[T]).v"},
	{"", "any(&with[T]{V, 1}).(*with[T]).v"},
	{"", "any(any(with[T]{V, 1})).(with[T]).v"},
	{"", "func() T { switch x := any(pairOf(V)).(type) { case [2]T: return x[1] }; panic(\"type\") }()"},
	{"", "holder[T](sole[T]{V}).get()"},
	{"", "holder[T](with[T]{V, 1}).get()"},
	{"", "holder[T](&with[T]{V, 1}).get()"},
	{"", "holder[T].get(with[T]{V, 1})"},
	{"", "func() T { return V }()"},
	{"", "func() T { x := V; f := func() with[T] { return with[T]{x, 1} }; return f().v }()"},
	{"", "func() T { f := with[T]{V, 1}.get; return f() }()"},
	{"", "func() (x T) { defer func() { x = V }(); return x }()"},
	{"", "func() (x T) { defer func(v with[T]) { x = v.v }(with[T]{V, 1}); return x }()"},
	{"", "func() (x T) { defer func() { x = recover().(with[T]).v }(); panic(with[T]{V, 1}) }()"},
	{"", "keep(V)"},
	{"", "last(V, V)"},
	{"", "func() T { _, x := swap(V, 1); return x }()"},
	{"", "*ref(V)"},
	{"", "(*ref(with[T]{V, 1})).v"},
	{"", "func() T { x := with[T]{V, 1}; y := x; p := &y; return p.v }()"},
	{"", "func() T { var x with[T]; x.v = V; return x.v }()"},
	{"", "func() T { x, y := V, V; if done > 5 { x = y }; return x }()"},
	{"", "func() T { var p atomic.Pointer[with[T]]; p.Store(&with[T]{V, 1}); return p.Load().v }()"},
	{"", "func() T { var p atomic.Value; p.Store(with[T]{V, 1}); return p.Load().(with[T]).v }()"},
	{"", "func() T { var p sync.Map; p.Store(1, with[T]{V, 1}); x, _ := p.Load(1); return x.(with[T]).v }()"},
	{"", "context.WithValue(context.Background(), key(0), with[T]{V, 1}).Value(key(0)).(with[T]).v"},
	{"", "func() T { var x failure[T]; errors.As(fmt.Errorf(\"x %w\", failure[T]{V}), &x); return x.v }()"},
	{"", "func() T { var x *failure[T]; errors.As(error(&failure[T]{V}), &x); return x.v }()"},
	{"", "func() (x T) { var o sync.Once; o.Do(func() { x = V }); return x }()"},
	{"T", "func() T { H = V; return H }()"},
	{"with[T]", "func() T { H = with[T]{V, 1}; return H.v }()"},
	{"with[T]", "func() T { H.v = V; return H.v }()"},
	{"*with[T]", "func() T { H = &with[T]{V, 1}; return H.v }()"},
	{"[2]T", "func() T { H[1] = V; return H[1] }()"},
	{"[]T", "func() T { H = append(H[:0], V); return H[0] }()"},
	{"any", "func() T { H = with[T]{V, 1}; return H.(with[T]).v }()"},
	{"func() T", "func() T { x := V; H = func() T { return x }; return H() }()"},
	{"holder[T]", "func() T { H = with[T]{V, 1}; return H.get() }()"},
	{"", "func() T { c := make(chan T, 1); go func(x T) { c <- x }(V); return <-c }()"},
	{"", "func() T { x := make([]T, done+1); x[done] = V; return x[done] }()"},
}

// carriedKinds gives for each kind of instruction a container that uses it.
// ChangeType and Convert do not apply to every type.
var carriedKinds = map[string]string{
	"Alloc":           "func() T { var x with[T]; x.v = V; return x.v }()",
	"BinOp":           "func() T { x, y := V, V; if done > 5 { x = y }; return x }()",
	"Call":            "keep(V)",
	"ChangeInterface": "any(any(with[T]{V, 1})).(with[T]).v",
	"Defer":           "func() (x T) { defer func(v with[T]) { x = v.v }(with[T]{V, 1}); return x }()",
	"Extract":         "func() T { _, x := swap(V, 1); return x }()",
	"Field":           "newTwo(V).v",
	"FieldAddr":       "func() T { var x with[T]; x.v = V; return x.v }()",
	"Go":              "func() T { c := make(chan T, 1); go func(x T) { c <- x }(V); return <-c }()",
	"If":              "func() T { x, y := V, V; if done > 5 { x = y }; return x }()",
	"Index":           "pairOf(V)[1]",
	"IndexAddr":       "[]T{V}[0]",
	"Jump":            "func() T { x, y := V, V; if done > 5 { x = y }; return x }()",
	"Lookup":          "map[int]T{1: V}[1]",
	"MakeChan":        "func() T { c := make(chan T, 1); c <- V; return <-c }()",
	"MakeClosure":     "func() T { x := V; f := func() with[T] { return with[T]{x, 1} }; return f().v }()",
	"MakeInterface":   "any(V).(T)",
	"MakeMap":         "map[int]T{1: V}[1]",
	"MakeSlice":       "func() T { x := make([]T, done+1); x[done] = V; return x[done] }()",
	"MapUpdate":       "map[int]T{1: V}[1]",
	"Next":            "func() (x T) { for _, x = range map[int]T{1: V} { }; return x }()",
	"Panic":           "func() (x T) { defer func() { x = recover().(with[T]).v }(); panic(with[T]{V, 1}) }()",
	"Phi":             "func() T { x, y := V, V; if done > 5 { x = y }; return x }()",
	"Range":           "func() (x T) { for _, x = range map[int]T{1: V} { }; return x }()",
	"Return":          "keep(V)",
	"RunDefers":       "func() (x T) { defer func() { x = recover().(with[T]).v }(); panic(with[T]{V, 1}) }()",
	"Select":          "func() T { c := make(chan T, 1); select { case c <- V: default: }; select { case x := <-c: return x } }()",
	"Send":            "func() T { c := make(chan T, 1); c <- V; return <-c }()",
	"Slice":           "append([]T(nil), V)[0]",
	"Store":           "func() T { var x with[T]; x.v = V; return x.v }()",
	"TypeAssert":      "any(V).(T)",
	"UnOp":            "*ref(V)"}

// carriedSetup lists containers that setup fills with a value V of any type T,
// and how an actor gets the value.
var carriedSetup = [][2]string{
	{"H := V", "H"},
	{"H := with[T]{V, 1}", "H.v"},
	{"H := sole[T]{V}", "H.v"},
	{"H := &deep[T]{1, with[T]{V, 1}}", "H.p.v"},
	{"H := [2]T{1: V}", "H[1]"},
	{"H := []T{V}", "H[0]"},
	{"H := [][]T{{V}}", "H[done/9][0]"},
	{"H := map[string]T{\"x\": V}", "H[\"x\"]"},
	{"H := map[string]*with[T]{\"x\": {V, 1}}", "H[\"x\"].v"},
	{"H := map[string]map[int]T{\"x\": {1: V}}", "H[\"x\"][1]"},
	{"H := make(chan T, 1); H <- V", "<-H"},
	{"H := make(chan with[T], 1); H <- with[T]{V, 1}", "(<-H).v"},
	{"H := any(V)", "H.(T)"},
	{"H := []any{1, with[T]{V, 1}}", "H[1].(with[T]).v"},
	{"H := map[string]any{\"x\": V}", "H[\"x\"].(T)"},
	{"H := func() T { return V }", "H()"},
	{"H := map[string]func() T{\"x\": func() T { return V }}", "H[\"x\"]()"},
	{"H := with[T]{V, 1}.get", "H()"},
	{"H := holder[T](with[T]{V, 1})", "H.get()"},
	{"var H atomic.Pointer[T]; { x := V; H.Store(&x) }", "*H.Load()"},
	{"var H atomic.Value; H.Store(with[T]{V, 1})", "H.Load().(with[T]).v"},
	{"var H sync.Map; H.Store(1, V)", "func() T { x, _ := H.Load(1); return x.(T) }()"},
	{"H := context.WithValue(context.Background(), key(0), V)", "H.Value(key(0)).(T)"},
	{"H := error(failure[T]{V})", "func() T { var x failure[T]; errors.As(H, &x); return x.v }()"},
}

// carriedWrites lists changes of the slots after which one of them holds 7 or
// another one than before does. P is an expression for all slots.
var carriedWrites = []string{
	"copy(P, []slot{2: {n: 7}})", "copy((P)[1:], []slot{1: {n: 7}})", "copy(P, func() []slot { return []slot{2: {n: 7}} }())", "copy(P, start)", "copy(P[2:], start[2:])",
	"array = [3]slot{2: {n: 7}}", "array = startArray()", "array = map[int][3]slot{1: {2: {n: 7}}}[1]", "array = any(startArray()).([3]slot)",
	"_ = append((P)[:0], start...)", "_ = append((P)[:2], slot{n: 7})", "for i := range P { (P)[i] = start[i] }", "for i := range P { if i == 2 { (P)[i].n = 7 } }",
	"{ view = P; copy(view, start) }", "{ view = P; _ = append(view[:2], slot{n: 7}) }", "for i := range P { (P)[i].n = 7 }; { view = P; clear(view[1:]) }",
	"(P)[2] = slot{n: 7}", "(P)[2].n = 7", "{ p := &(P)[2]; p.n = 7 }", "for i, v := range start { (P)[i] = v }", "{ x := (P)[2:]; x[0].n = 7 }", "for i := range P { (P)[i].n = 7; if i == 0 { break } }",
	"for i := range P { (P)[i].n = 7 }; clear((P)[1:])", "for i := range P { (P)[i].n = 7 }; clear((P)[:2])", "for i := range P { (P)[i].n = 7 }; array = [3]slot{}; (P)[2].n = 7",
	"(P)[1], (P)[2] = slot{}, slot{n: 7}", "H.CompareAndSwap(nil, &(P)[2]); H.Load().n = 7", "slices.Reverse(P); (P)[2].n = 7", "_ = append((P)[:1], slot{n: 7}, slot{n: 7})",
}

// carriedForms lists programs that once passed with symmetry, and others of
// their kind. The parts are what setup does, a condition of the first worker and
// one of the reader.
var carriedForms = [][3]string{
	{"var cur job", "false", "func() bool { cur = job{&slots[2], 1}; return cur.p.n == 1 }()"},
	{"jobs := make(chan job, 1)", "false", "func() bool { jobs <- job{&slots[2], 1}; j := <-jobs; return j.p.n == 1 }()"},
	{"", "false", "func() bool { var x any = job{&slots[2], 1}; return x.(job).p.n == 1 }()"},
	{"", "false", "func() bool { for i := range slots { if slots[i].row[i] == 1 { return true } }; return false }()"},
	{"", "false", "string(bytes) == \"001\""},
	{"", "false", "strings.Join(words, \",\") == \"0,0,1\""},
	{"", "newTicket(id).id == 2", "false"},
	{"leader := map[string]*int{\"leader\": &slots[2].n}", "false", "*leader[\"leader\"] == 1"},
	{"named := map[string]chan int{\"last\": slots[2].c}", "false", "len(named[\"last\"]) == 1"},
	{"s.Invariant(func() bool { return string(bytes) != \"001\" || done != 1 })", "false", "false"},
	{"s.Invariant(func() bool { return strings.Join(words, \"\") != \"001\" || done != 1 })", "false", "false"},
	{"s.Invariant(func() bool { n := 0; for i := range slots { n += slots[i].row[i] }; return n != 1 || done != 1 })", "false", "false"},
	// It changes a slot through what it captured.
	{"c := slots[2].c", "false", "func() bool { if len(c) > 0 { <-c }; n := 0; for i := range slots { n += len(slots[i].c) }; return n == 0 }()"},
	{"c := slots[2].c", "false", "func() bool { mu.Unlock(); <-c; mu.Lock(); n := 0; for i := range slots { n += len(slots[i].c) }; return n == 0 }()"},
	{"c := slots[2].c", "false", "func() bool { select { case <-c: return true; default: return false } }()"},
	{"m := slots[2].m", "false", "func() bool { delete(m, \"x\"); n := 0; for i := range slots { n += len(slots[i].m) }; return n == 0 }()"},
	{"m := slots[2].m", "false", "func() bool { m[\"y\"] = 1; n := 0; for i := range slots { if slots[i].n > 0 { n += len(slots[i].m) } }; return n == 2 }()"},
	{"m := slots[2].m", "false", "func() bool { clear(m); n := 0; for i := range slots { n += len(slots[i].m) }; return n == 0 }()"},
	{"var g marker = job{&slots[2], 1}", "false", "func() bool { g.mark(); return sevens(slots) == 1 }()"},
	{"", "false", "func() bool { var g marker = job{&slots[2], 1}; g.mark(); return sevens(slots) == 1 }()"},
	{"var g marker", "false", "func() bool { g = job{&slots[2], 1}; g.mark(); return sevens(slots) == 1 }()"},
	{"var f func()", "false", "func() bool { p := &slots[2]; f = func() { p.row[0] = 7 }; f(); return sevens(slots) == 1 }()"},
	{"p := &slots[2]; f := func() { p.row[0] = 7 }", "false", "func() bool { func(g func()) { g() }(f); return sevens(slots) == 1 }()"},
	{"p := &slots[2]; f := func() int { return p.n }; var g func() int", "false", "func() bool { g = f; return g() == 1 }()"},
	{"f := func() int { return slots[2].n }; g := map[int]func() int{1: f}", "false", "f() == 1 && g[1]() == 1"},
	{"f := func() int { return slots[2].n }; g := map[int]func() int{1: f}", "false", "func() bool { _ = f(); return g[1]() == 1 }()"},
	{"var o sync.Once", "false", "func() bool { p := &slots[2]; o.Do(func() { p.row[0] = 7 }); return sevens(slots) == 1 }()"},
	// It compares the index or a slot.
	{"limits := []int{1}", "int(id) < append([]int(nil), limits...)[0]", "false"},
	{"limits := []int{1}", "func() bool { x := make([]int, 1); copy(x, limits); return int(id) == x[0] }()", "false"},
	{"", "(sole[*slot]{&slots[id]} == sole[*slot]{&slots[2]})", "false"},
	{"", "(job{&slots[id], 1} == job{&slots[2], 1})", "false"},
	{"end := any(&slots[2])", "any(&slots[id]) == end", "false"},
	{"end := slots[2].c", "slots[id].c == end", "false"},
	{"end := &slots[2].n", "&slots[id].n == end", "false"},
	{"end := []chan int{slots[2].c}", "slots[id].c == end[0]", "false"},
	{"", "[1]worker{id}[0] == 2", "false"},
	{"", "newOne(id) == newOne(worker(2))", "false"},
	{"", "newOne(newOne(id)).v.v == 2", "false"},
	{"", "bytesAt[newTicket(id).id] == 1", "false"},
	{"", "func() [1]worker { return [1]worker{id} }()[0] == 2", "false"},
	{"one := &sole[*slot]{&slots[2]}; var cur *sole[*slot]", "false", "func() bool { cur = one; x := *cur; return x.v.n == 1 }()"},
	{"log := []int{7}", "false", "func() bool { log = append(log, slots[2].n); return log[1] == 1 }()"},
	{"one := []*slot{&slots[2]}", "false", "slices.Clone(one)[0].n == 1"},
	// It reads the slots in order, or some of them.
	{"var j joiner = joined{}", "false", "j.join(words) == \"001\""},
	{"", "false", "slices.Contains(words[2:], \"1\")"},
	{"", "false", "strings.Join(slices.Clone(words), \"\") == \"001\""},
	{"", "false", "strings.Join(append([]string{\"x\"}, words...), \"\") == \"x001\""},
	{"view := struct{ all []string }{words}", "false", "strings.Join(view.all, \"\") == \"001\""},
	{"view := &struct{ all []string }{}", "false", "func() bool { view.all = words; return strings.Join(view.all, \"\") == \"001\" }()"},
	{"view := map[int][]byte{1: bytes}", "false", "string(view[1]) == \"001\""},
	{"views := make(chan []byte, 1); views <- bytes", "false", "string(<-views) == \"001\""},
	{"var view any = bytes", "false", "string(view.([]byte)) == \"001\""},
	{"", "false", "string(keep(bytes)[:]) == \"001\""},
	{"", "false", "func() bool { s := \"\"; for _, w := range words { s += w }; return s == \"001\" }()"},
	{"rows := [][]byte{bytes[:1], bytes[1:2], bytes[2:]}", "false", "func() bool { s := \"\"; for i := range rows { s += string(rows[i]) }; return s == \"001\" }()"},
	{"rows := []*slot{&slots[0], &slots[1], &slots[2]}", "false", "func() bool { n := 0; for i, p := range rows { n += p.row[i] }; return n == 1 }()"},
}

// carriedFair lists code of a worker that symmetry has to accept, with a value V
// for its own slot.
var carriedFair = [][3]string{
	{"*slot", "&slots[id]", "(V).n"},
	{"*int", "&slots[id].n", "*(V)"},
	{"job", "job{&slots[id], 1}", "(V).p.n"},
	{"int", "slots[id].n", "(V)"},
}

const carryHelpers = `
type slot struct {
	n   int
	row [3]int
	c   chan int
	m   map[string]int
}
type job struct {
	p    *slot
	prio int
}
type ticket struct{ id int }
type marker interface{ mark() }
type joiner interface{ join([]string) string }
type joined struct{}
type key int
type getter interface{ val() int }
type holder[T any] interface{ get() T }
type sole[T any] struct{ v T }
type with[T any] struct {
	v T
	n int
}
type deep[T any] struct {
	n int
	p with[T]
}
type failure[T any] struct{ v T }

func (s *slot) val() int              { return s.n }
func (x sole[T]) get() T               { return x.v }
func (x with[T]) get() T               { return x.v }
func (failure[T]) Error() string      { return "failure" }
func newOne[T any](v T) sole[T]        { return sole[T]{v} }
func newTwo[T any](v T) with[T]        { return with[T]{v, 1} }
func newRef[T any](v T) *with[T]       { return &with[T]{v, 1} }
func pairOf[T any](v T) [2]T           { return [2]T{1: v} }
func keep[T any](v T) T               { return v }
func ref[T any](v T) *T               { return &v }
func last[T any](v ...T) T            { return v[len(v)-1] }
func swap[T, U any](v T, u U) (U, T)  { return u, v }
func newTicket(id worker) ticket      { return ticket{int(id)} }
func (joined) join(p []string) string { return strings.Join(p, "") }
func (j job) mark()                   { j.p.row[0] = 7 }
func sevens(p []slot) (n int)         { for i := range p { if p[i].row[0] == 7 && p[i].n == 1 { n++ } }; return n }
func startArray() [3]slot             { return [3]slot{2: {n: 7}} }
func cell(p *slot, i int) int         { return p.row[i] }
func marks(p []slot) (x []int)        { for i := range p { x = append(x, p[i].n) }; return x }
`

// carryScenario has three workers that each mark their slot. The reader gets a
// number and fails depending on it.
const carryScenario = `
func s%d(s *schedtest.Scenario) {
	var mu sync.Mutex
	bytesAt := []int{0, 0, 1}
	_ = bytesAt
	slots, bytes, words, done := make([]slot, 3), []byte("000"), []string{"0", "0", "0"}, 0
	for i := range slots {
		slots[i].c, slots[i].m = make(chan int, 1), map[string]int{}
	}
	%s
	for id := range worker(3) {
		s.Go("worker", func(a *schedtest.Actor) {
			mu.Lock()
			slots[id].n, slots[id].row[2], bytes[id], words[id] = 1, 1, '1', "1"
			slots[id].c <- 1
			slots[id].m["x"] = 1
			done++
			first := done == 1
			if first && %s {
				panic("asymmetric")
			}
			mu.Unlock()
		})
	}
	s.Go("reader", func(a *schedtest.Actor) {
		mu.Lock()
		if %s && done == 1 {
			panic("asymmetric")
		}
		mu.Unlock()
	})
	schedtest.Lanes(s, 0, slots)
	schedtest.Lanes(s, 0, bytes)
	schedtest.Lanes(s, 0, words)
}
`

// carryWrite has a reader that changes the slots after the first worker ran. The
// worker looks at its slot again.
const carryWrite = `
func s%d(s *schedtest.Scenario) {
	var mu sync.Mutex
	var array [3]slot
	slots, start, done, ran := array[:], []slot{2: {n: 7}}, 0, false
	var view []slot
	_, _ = start, view
	var H atomic.Pointer[slot]
	_ = &H
	%s
	for id := range worker(3) {
		s.Go("worker", func(a *schedtest.Actor) {
			mu.Lock()
			done++
			first := done == 1
			mu.Unlock()
			a.Step("work")
			mu.Lock()
			if first && ran && slots[id].n == 7 {
				panic("asymmetric")
			}
			mu.Unlock()
		})
	}
	s.Go("reader", func(a *schedtest.Actor) {
		mu.Lock()
		if done == 1 {
			%s
			ran = true
		}
		mu.Unlock()
	})
	schedtest.Lanes(s, 0, slots)
}
`

// carrier writes programs that take apart and put together values that lead to
// slots.
type carrier struct {
	*rand.Rand
	setup string // of the program so far
	names int
}

// through passes v through up to n containers.
func (r *carrier) through(typ, v string, n int) string {
	for range r.IntN(n + 1) {
		way := carriedThrough[r.IntN(len(carriedThrough))]
		next := r.named(way[1])
		if way[0] != "" {
			r.setup += "; var " + r.named("H") + " " + way[0] + "; _ = &" + r.named("H")
			r.names++
		}
		if v = "(" + carriedValue.ReplaceAllLiteralString(next, v) + ")"; len(v) > 500 {
			return r.typed(typ, v)
		}
		r.setup = r.typed(typ, r.setup)
		v = r.typed(typ, v)
	}
	return v
}

var carriedType, carriedName, carriedValue = regexp.MustCompile(`\bT\b`), regexp.MustCompile(`\bH\b`), regexp.MustCompile(`\bV\b`)

func (r *carrier) typed(typ, code string) string {
	return carriedType.ReplaceAllLiteralString(code, typ)
}

func (r *carrier) named(code string) string {
	return carriedName.ReplaceAllLiteralString(code, "h"+strconv.Itoa(r.names))
}

// value returns an expression for v, which can go through a container that setup
// fills and others.
func (r *carrier) value(typ, v string) string {
	if r.IntN(3) == 0 {
		way := carriedSetup[r.IntN(len(carriedSetup))]
		v = r.through(typ, v, 1)
		r.setup += "; " + r.typed(typ, carriedValue.ReplaceAllLiteralString(r.named(way[0]), v)) + "; _ = &" + r.named("H")
		v = "(" + r.typed(typ, r.named(way[1])) + ")"
		r.names++
	}
	return r.through(typ, v, 2)
}

func (r *carrier) scenario(i int) string {
	r.setup, r.names = "", 0
	setup := func() string { return strings.TrimPrefix(r.setup, "; ") }
	at := func(v string) string { return strings.ReplaceAll(v, "K", "2") }
	worker, reader := "false", "false"
	switch k := r.IntN(12); {
	case k < 5:
		c := carried[r.IntN(len(carried))]
		reader = carriedValue.ReplaceAllLiteralString(c[2], r.value(c[0], at(c[1]))) + " == 1"
	case k < 7:
		c := carriedAll[r.IntN(len(carriedAll))]
		reader = carriedValue.ReplaceAllLiteralString(at(c[2]), r.value(c[0], c[1])) + " == 1"
	case k == 7:
		c := carriedOrder[r.IntN(len(carriedOrder))]
		reader = r.through("int", c[1], 1) + " == 1"
		r.setup += "; " + c[0]
	case k == 8:
		worker = r.through("worker", "id", 2) + " == 2"
		if r.IntN(2) == 0 {
			worker = "bytesAt[" + r.through("worker", "id", 2) + "] == 1"
		}
	case k == 9:
		change := carriedWrites[r.IntN(len(carriedWrites))]
		return fmt.Sprintf(carryWrite, i, setup(), strings.ReplaceAll(change, "P", "slots"))
	default:
		c := carriedFair[r.IntN(len(carriedFair))]
		worker = carriedValue.ReplaceAllLiteralString(c[2], r.through(c[0], c[1], 1)) + " != 1"
	}
	if reader != "false" && r.IntN(6) == 0 {
		// Containers can allocate, send on a channel or update a map.
		// Evaluate them in the reader so the invariant stays read-only.
		r.setup += "; valid := true; s.Invariant(func() bool { return valid })"
		reader = "func() bool { valid = !(" + reader + ") || done != 1; return false }()"
	}
	return fmt.Sprintf(carryScenario, i, setup(), worker, reader)
}

// TestLaneCarried compares symmetry with the full search for fixed programs.
func TestLaneCarried(t *testing.T) {
	var programs []string
	for i, code := range carriedForms {
		programs = append(programs, fmt.Sprintf(carryScenario, i, code[0], code[1], code[2]))
	}
	for _, change := range carriedWrites {
		programs = append(programs, fmt.Sprintf(carryWrite, len(programs), "", strings.ReplaceAll(change, "P", "slots")))
	}
	programs[0] = carryHelpers + programs[0]
	if n := testLaneSources(t, programs, schedtest.ModelConfig{}); n[1] > 0 {
		t.Errorf("%d programs pass the full search", n[1])
	}
}

// TestLaneContainers passes every kind of value through every container, and
// checks that this uses each kind of instruction that computes a value.
func TestLaneContainers(t *testing.T) {
	programs := laneContainers(slices.Concat(carried, carriedAll, [][3]string{carriedIndex}))
	if n := testLaneSources(t, programs, schedtest.ModelConfig{}); n[1] > 0 {
		t.Errorf("%d programs pass the full search", n[1])
	}

	// The container that each kind of instruction belongs to.
	missing := instructionKinds(t)
	delete(missing, "ChangeType")
	delete(missing, "Convert")
	for kind, code := range carriedKinds {
		delete(missing, kind)
		if !slices.ContainsFunc(carriedThrough, func(way [2]string) bool { return way[1] == code }) {
			t.Errorf("no container for ssa.%s: %s", kind, code)
		}
	}
	if len(missing) > 0 {
		t.Errorf("no container for %v", slices.Sorted(maps.Keys(missing)))
	}
}

var carriedIndex = [3]string{"worker", "id", "flag((V) == 2)"}

func laneContainers(values [][3]string) []string {
	var programs []string
	add := func(c [3]string, setup, v string) {
		r := &carrier{}
		code := func(s string) string {
			return carriedValue.ReplaceAllLiteralString(r.typed(c[0], r.named(s)), strings.ReplaceAll(c[1], "K", "2"))
		}
		worker, reader := "false", carriedValue.ReplaceAllLiteralString(strings.ReplaceAll(c[2], "K", "2"), "("+code(v)+")")+" == 1"
		if c == carriedIndex {
			worker, reader = reader, worker
		}
		programs = append(programs, fmt.Sprintf(carryScenario, len(programs), code(setup), worker, reader))
	}
	for _, c := range values {
		for _, way := range carriedThrough {
			setup := ""
			if way[0] != "" {
				setup = "var H " + way[0] + "; _ = &H"
			}
			add(c, setup, way[1])
		}
		for _, way := range carriedSetup {
			if c[0] != "int" && c != carriedIndex { // setup would copy the number
				add(c, way[0]+"; _ = &H", way[1])
			}
		}
	}
	programs[0] = carryHelpers + programs[0]
	return programs
}

// TestLaneFormatRefusals keeps direct coverage of composite fmt operands.
// A refusal is not evidence that symmetry found the same scenario failure.
func TestLaneFormatRefusals(t *testing.T) {
	programs := laneContainers([][3]string{
		{"[]slot", "slots[:]", "flag(fmt.Sprint(marks(V)) == \"[0 0 1]\")"},
		{"[]byte", "bytes", "flag(fmt.Sprint(V) == \"[48 48 49]\")"},
		{"[]byte", "bytes", "flag(fmt.Sprintf(\"%s\", V) == \"001\")"},
		{"[]string", "words", "flag(fmt.Sprint(V) == \"[0 0 1]\")"},
	})
	for _, code := range [][3]string{
		{"", "fmt.Sprint(newTicket(id)) == \"{2}\"", "false"},
		{"rows := []struct{ all []string }{{words}}", "false", "fmt.Sprint(rows) == \"[{[0 0 1]}]\""},
		{"var view any = words", "false", "fmt.Sprint(view) == \"[0 0 1]\""},
		{"", "false", "(fmt.Sprint(struct{ all []string }{words}) == \"{[0 0 1]}\")"},
	} {
		programs = append(programs, fmt.Sprintf(carryScenario, len(programs), code[0], code[1], code[2]))
	}
	testLanePrograms(t, programs, schedtest.ModelConfig{}, true)
}

// TestLaneCarry passes values that lead to a slot, or to all of them, through
// containers, calls and instructions. Symmetry has to find what an actor learns
// from them, or be unavailable.
func TestLaneCarry(t *testing.T) {
	r := &carrier{Rand: rand.New(rand.NewPCG(3, 4))}
	var programs []string
	for i := range 300 {
		programs = append(programs, r.scenario(i))
	}
	programs[0] = carryHelpers + programs[0]
	n := testLaneSources(t, programs, schedtest.ModelConfig{})
	if n[0] < 200 || n[2] < 40 {
		t.Errorf("%d programs fail, and symmetry reduces %d of %d", n[0], n[2], n[1])
	}
}
