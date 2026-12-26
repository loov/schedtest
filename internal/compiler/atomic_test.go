package compiler

import (
	"strings"
	"testing"
)

// TestAtomicConfinement checks that an atomic method can only use the world
// and its arguments. The plan calls the method as written on a copy of the
// world, so anything else would carry over from one path to the next. An
// empty want accepts the method.
func TestAtomicConfinement(t *testing.T) {
	for _, tt := range []struct{ name, decl, body, want string }{
		{"mutex", "var mu sync.Mutex", "mu.Lock(); defer mu.Unlock(); w.N++", "actor.go:11:26: package variable mu"},
		{"read", "var total int", "w.N = total", "package variable total"},
		{"write", "var total int", "total++; w.N++", "package variable total"},
		{"parentheses", "var total int", "(total)++; w.N++", "package variable total"},
		{"pointer", "var total int", "p := &total; *p++", "package variable total"},
		{"field", "var state struct{ N int }", "state.N++", "package variable state"},
		{"helper", "var total int\nfunc bump() { total++ }", "bump()", "actor.go:10:15: package variable total"},
		{"helper method", "var total int\nfunc (w *World) bump() { total++ }", "w.bump()", "package variable total"},
		{"nested helper", "var total int\nfunc bump() { again(3) }\nfunc again(n int) { if n > 0 { again(n-1) }; total++ }", "bump()", "package variable total"},
		{"generic helper", "var total int\nfunc bump[T any](v T) T { total++; return v }", "w.N = bump(1)", "package variable total"},
		{"function value", "var total int\nfunc bump() { total++ }", "f := bump; f()", "package variable total"},
		{"method value", "var total int\nfunc (w *World) bump() { total++ }", "f := w.bump; f()", "package variable total"},
		{"method expression", "var total int\nfunc (w *World) bump() { total++ }", "(*World).bump(w)", "package variable total"},
		{"closure", "var total int", "func() { total++ }()", "package variable total"},
		{"deferred closure", "var total int", "defer func() { total++ }()", "package variable total"},
		{"loop", "var total int", "for i := range 3 { if i == 2 { total++ } }", "package variable total"},
		{"interface", "var total int\ntype adder interface{ add() }\ntype one struct{}\nfunc (one) add() { total++ }", "var i adder = one{}; i.add()", "package variable total"},
		{"embedded", "var total int\ntype one struct{}\nfunc (one) add() { total++ }\ntype two struct{ one }", "two{}.add()", "package variable total"},
		{"generic type", "var total int\ntype box[T any] struct{ v T }\nfunc (b box[T]) add() { total++ }", "box[int]{}.add()", "package variable total"},
		{"printed", "var total int\ntype one int\nfunc (one) String() string { total++; return \"\" }", "w.S = fmt.Sprint(one(1))", "package variable total"},
		{"printed field", "var total int\ntype one int\nfunc (one) String() string { total++; return \"\" }\ntype card struct{ N one }", "w.S = fmt.Sprint([]card{{1}})", "package variable total"},
		{"printed value", "", "f := fmt.Sprint; w.S = f(1)", "fmt.Sprint used as a value"},
		{"compared error", "var total int\ntype bad struct{}\nfunc (bad) Error() string { return \"\" }\nfunc (bad) Is(error) bool { total++; return false }", "if errors.Is(bad{}, nil) { w.N++ }", "package variable total"},
		{"sorted", "var total int\ntype list []int\nfunc (l list) Len() int { total++; return len(l) }\nfunc (l list) Less(i, j int) bool { return l[i] < l[j] }\nfunc (l list) Swap(i, j int) {}", "sort.Sort(list{1})", "package variable total"},
		{"foreign variable", "", "w.N = len(os.Args)", "package variable Args"},
		{"foreign write", "", "strconv.ErrRange = nil", "package variable ErrRange"},
		{"foreign element", "", "unicode.Upper.R16[0].Lo = 1", "package variable Upper"},
		{"foreign element increment", "", "unicode.Upper.R16[0].Lo++", "package variable Upper"},
		{"foreign element update", "", "(unicode.Upper.R16[0].Lo) += 1", "package variable Upper"},
		{"foreign element address", "", "p := &unicode.Upper.R16[0]; p.Lo = 1", "package variable Upper"},
		{"foreign alias", "", "t := unicode.Upper; t.R16[0].Lo = 1", "package variable Upper"},
		{"foreign slice alias", "", "l := unicode.Upper.R16; l[0].Lo = 1", "package variable Upper"},
		{"foreign reslice", "", "l := unicode.Upper.R16[:1]; l[0].Lo = 1", "package variable Upper"},
		{"foreign field", "", "unicode.Upper.LatinOffset = 1", "package variable Upper"},
		{"foreign dereference", "", "*unicode.Upper = unicode.RangeTable{}", "package variable Upper"},
		{"foreign copy", "", "t := *unicode.Upper; t.R16[0].Lo = 1", "package variable Upper"},
		{"foreign range", "", "for _, t := range unicode.GraphicRanges { t.R16[0].Lo = 1 }", "package variable GraphicRanges"},
		{"foreign range target", "", "for unicode.Upper.LatinOffset = range 3 {}", "package variable Upper"},
		{"foreign range over an element", "", "for i := range unicode.CaseRanges[0].Delta[:] { w.N = i }", "package variable CaseRanges"},
		{"foreign map entry", "", "unicode.CategoryAliases[\"x\"] = \"y\"", "package variable CategoryAliases"},
		{"foreign map delete", "", "delete(unicode.CategoryAliases, \"x\")", "package variable CategoryAliases"},
		{"foreign map value", "", "unicode.Scripts[\"Han\"].R16[0].Lo = 1", "package variable Scripts"},
		{"foreign argument", "func set(t *unicode.RangeTable) { t.LatinOffset = 1 }", "set(unicode.Upper)", "package variable Upper"},
		{"foreign generic argument", "", "slices.Reverse(unicode.Upper.R16)", "package variable Upper"},
		{"foreign copy target", "", "copy(unicode.Upper.R16, []unicode.Range16{{}})", "package variable Upper"},
		{"foreign clear", "", "clear(unicode.Upper.R16)", "package variable Upper"},
		{"foreign closure", "", "f := func() *unicode.RangeTable { return unicode.Upper }; f().LatinOffset = 1", "package variable Upper"},
		{"foreign literal", "", "l := []*unicode.RangeTable{unicode.Upper}; l[0].LatinOffset = 1", "package variable Upper"},
		{"foreign interface", "", "x := any(unicode.Upper); x.(*unicode.RangeTable).LatinOffset = 1", "package variable Upper"},
		{"foreign special case data", "", "c := unicode.TurkishCase; c[0].Lo = 1", "package variable TurkishCase"},
		{"printed address", "", "w.S = fmt.Sprint(&w.N)", "may print an address"},
		{"printed pointer variable", "", "p := &w.N; w.S = fmt.Sprintln(p)", "may print an address"},
		{"printed pointer in a list", "", "w.S = fmt.Sprint([]*int{&w.N})", "may print an address"},
		{"printed pointer in an array", "", "w.S = fmt.Sprint([1]*int{&w.N})", "may print an address"},
		{"printed pointer in a map", "", "w.S = fmt.Sprint(map[string]*int{\"a\": &w.N})", "may print an address"},
		{"printed pointer key", "", "w.S = fmt.Sprint(map[*int]int{&w.N: 1})", "may print an address"},
		{"printed pointer field", "type card struct{ P *int }", "w.S = fmt.Sprint(&card{&w.N})", "may print an address"},
		{"printed pointer to a pointer", "", "p := &w.A; w.S = fmt.Sprint(&p)", "may print an address"},
		{"printed function", "", "w.S = fmt.Sprint(func() {})", "may print an address"},
		{"printed function field", "type card struct{ f func() }", "w.S = fmt.Sprint(card{})", "may print an address"},
		{"printed world in a list", "", "w.S = fmt.Sprint([]*World{w})", "may print an address"},
		{"printed any", "", "var x any = &w.N; w.S = fmt.Sprint(x)", "may print an address"},
		{"printed any in a list", "", "w.S = fmt.Sprint([]any{w})", "may print an address"},
		{"printed through a helper", "func show(args ...any) string { return fmt.Sprint(args...) }", "w.S = show(&w.N)", "may print an address"},
		{"printed through a generic helper", "func show[T any](v T) string { return fmt.Sprint(v) }", "w.S = show(&w.N)", "may print an address"},
		{"printed through a returned any", "func (w *World) at() any { return &w.N }", "w.S = fmt.Sprint(w.at())", "may print an address"},
		{"printed in a closure", "", "f := func() { w.S = fmt.Sprint(&w.N) }; f()", "may print an address"},
		{"printed in a loop", "", "for _, p := range []*int{&w.N} { w.S += fmt.Sprint(p) }", "may print an address"},
		{"printed alias", "type ref = *int", "var p ref = &w.N; w.S = fmt.Sprint(p)", "may print an address"},
		{"printed through a reused variable", "", "var x any; x, y := &w.N, 1; w.N = y; w.S = fmt.Sprint(x)", "may print an address"},
		{"printed through a tuple", "func two(p *int) (*int, int) { return p, 1 }", "var x any; x, w.N = two(&w.N); w.S = fmt.Sprint(x)", "may print an address"},
		{"printed through a field", "type card struct{ X any }", "c := card{X: &w.N}; w.S = fmt.Sprint(c)", "may print an address"},
		{"printed through an element without a type", "type card struct{ X any }", "l := []*card{{&w.N}}; w.S = fmt.Sprint(*l[0])", "may print an address"},
		{"printed through a loop variable", "", "var x any; for _, x = range []*int{&w.N} {}; w.S = fmt.Sprint(x)", "loop into an interface variable"},
		{"printed through a range over any", "", "for _, x := range []any{&w.N} { w.S = fmt.Sprint(x) }", "may print an address"},
		{"formatted address", "", "w.S = fmt.Sprintf(\"%d\", &w.N)", "may print an address"},
		{"formatted into an error", "", "w.S = fmt.Errorf(\"at %v\", &w.N).Error()", "may print an address"},
		{"appended address", "", "w.S = string(fmt.Append(nil, &w.N))", "may print an address"},
		{"formatted slice address", "", "w.S = fmt.Sprintf(\"%p\", []int{1})", "may print an address"},
		{"formatted indexed address", "", "w.S = fmt.Sprintf(\"%[1]p\", w)", "may print an address"},
		{"slice with an unknown format", "", "w.S = fmt.Sprintf(w.S, []int{1})", "may print an address"},
		{"appended format", "", "w.S = string(fmt.Appendf(nil, \"%p\", w))", "may print an address"},
		{"String without its verb", "type one struct{ p *int }\nfunc (o one) String() string { return \"\" }", "w.S = fmt.Sprintf(\"%d\", one{&w.N})", "may print an address"},
		{"String with Go syntax", "type one struct{ p *int }\nfunc (o one) String() string { return \"\" }", "w.S = fmt.Sprintf(\"%#v\", one{&w.N})", "may print an address"},
		{"String of an unexported field", "type one struct{ p *int }\nfunc (o one) String() string { return \"\" }\ntype card struct{ o one }", "w.S = fmt.Sprint(card{one{&w.N}})", "may print an address"},
		{"error in an unexported field", "type card struct{ err error }", "w.S = fmt.Sprint(card{errors.New(\"x\")})", "may print an address"},
		{"String with a pointer receiver", "type one struct{ p *int }\nfunc (o *one) String() string { return \"\" }", "w.S = fmt.Sprint(one{&w.N})", "may print an address"},
		{"go", "", "go func() {}()", "go statement"},
		{"make channel", "", "c := make(chan int, 1); w.N = len(c)", "channel operation"},
		{"channel type", "type pipe chan int", "c := make(pipe, 1); w.N = len(c)", "value of type pipe"},
		{"select", "", "select {}", "channel operation"},
		{"nil receive", "type pipe chan int", "<-pipe(nil)", "channel receive"},
		{"local mutex", "", "var mu sync.Mutex; mu.Lock()", "call of sync.Mutex.Lock"},
		{"atomic function", "var n int64", "w.N = int(atomic.AddInt64(&n, 1))", "call of atomic.AddInt64"},
		{"atomic local", "", "var n atomic.Int64; n.Add(1)", "call of atomic.Int64.Add"},
		{"lock in a struct", "type locked struct{ mu sync.Mutex; N int }", "var l locked; w.N = l.N", "value of type locked"},
		{"lock behind an interface", "type locked struct{ sync.Mutex }", "var l sync.Locker = &locked{}; l.Lock()", "value of type"},
		{"lock through a type argument", "func zero[T any]() (v T) { return }", "zero[sync.Mutex]()", "value of type sync.Mutex"},
		{"output", "", "fmt.Println(w.N)", "call of fmt.Println"},
		{"builtin output", "", "println(w.N)", "call of println"},
		{"clock", "", "w.N = time.Now().Nanosecond()", "call of time.Now"},
		{"random", "", "w.N = rand.Int()", "call of rand.Int"},
		{"map delete callback", "", "maps.DeleteFunc(map[int]int{1:1,2:2},func(k,v int)bool{w.N=k;return false})", "call of maps.DeleteFunc"},
		{"map compare callback", "func (w *World) equal(a,b int)bool{w.N=a;return true}", "m:=map[int]int{1:1,2:2}; maps.EqualFunc(m,m,w.equal)", "call of maps.EqualFunc"},
		{"map callback alias", "", "f:=maps.DeleteFunc[map[int]int];f(map[int]int{},func(k,v int)bool{return false})", "call of maps.DeleteFunc"},
		{"map equality panic", "", "m:=map[int]any{1:1,2:[]int{1}};maps.Equal(m,map[int]any{1:2,2:[]int{1}})", "comparison can panic"},
		{"map equality alias", "type pair = struct{ A [1]any }", "f:=maps.Equal[map[int]pair,map[int]pair];f(nil,nil)", "comparison can panic"},
		{"map equality generic", "func eq[V comparable](m map[int]V)bool{return maps.Equal(m,m)}", "eq(map[int]any{})", "comparison can panic"},
		{"map equality values", "type pair struct{ N float64; P *int }", "m:=map[int][1]pair{};maps.Equal(m,maps.Clone(m));maps.Copy(m,m)", ""},
		{"String panic", "type card struct{ p *int };func(c card)String()string{panic(c.p)}", "w.S=fmt.Sprint(card{&w.N})", "may print an address"},
		{"Error panic", "type card struct{ p *int };func(c *card)Error()string{panic(c.p)}", "w.S=fmt.Sprint(&card{&w.N})", "may print an address"},
		{"Format panic", "type card struct{ p *int };func(c card)Format(fmt.State,rune){func(){panic(c.p)}()}", "w.S=fmt.Sprintf(\"%d\",card{&w.N})", "may print an address"},
		{"String helper panic", "type card struct{ p *int };func(c card)String()string{fail(c.p);return \"\"};func fail[T any](p T){panic(p)}", "if w.N>0 {fail(&w.N)};w.S=fmt.Sprint(card{&w.N})", "may print an address"},
		{"String panic through interface", "type card struct{ p *int };func(c card)String()string{var x any = c.p;panic(x)}", "w.S=fmt.Sprint(card{&w.N})", "may print an address"},
		{"String panic text", "type card struct{ p *int };func(c card)String()string{panic(*c.p)}", "w.S=fmt.Sprint(card{&w.N})", ""},
		{"unrelated panic", "type card int;func(card)String()string{return \"\"}", "if w.N>0 {panic(&w.N)};w.S=fmt.Sprint(card(1))", ""},
		{"invalid wrap", "type card struct{ P *int };func(card)String()string{return \"\"}", "w.S=fmt.Errorf(\"%w\",any(card{&w.N})).Error()", "may print an address"},
		{"invalid wrap helper", "type card struct{ P *int };func(card)String()string{return \"\"};func wrap(x any)string{return fmt.Errorf(\"%[1]w\",x).Error()}", "w.S=wrap(card{&w.N})", "may print an address"},
		{"invalid wrap interface", "type card struct{ P *int };func(card)String()string{return \"\"}", "var x fmt.Stringer=card{&w.N};w.S=fmt.Errorf(\"%w\",x).Error()", "may print an address"},
		{"invalid wrap formatter", "type card struct{ P *int };func(card)Format(fmt.State,rune){}", "w.S=fmt.Errorf(\"%w\",&card{&w.N}).Error()", "may print an address"},
		{"invalid wrap nested", "type card struct{ P *int };func(card)String()string{return \"\"}", "w.S=fmt.Errorf(\"%w\",[]card{{&w.N}}).Error()", "may print an address"},
		{"invalid wrap outside Errorf", "type card struct{ P *int };func(card)Error()string{return \"\"}", "w.S=fmt.Sprintf(\"%w\",card{&w.N})", "may print an address"},
		{"valid wrap", "type card struct{ P *int };func(card)Error()string{return \"\"}", "w.S=fmt.Errorf(\"%w\",card{&w.N}).Error()", ""},
		{"escaped wrap", "type card struct{ P *int };func(card)String()string{return \"\"}", "w.S=fmt.Sprintf(\"%%w %s\",card{&w.N})", ""},
		{"formatter address", "", "w.S=fmt.Sprintf(\"%p\",big.NewInt(1))", "may print an address"},
		{"formatter indexed", "type num int;func(*num)Format(fmt.State,rune){}", "w.S=fmt.Sprintf(\"%[1]p\",new(num))", "may print an address"},
		{"formatter dynamic", "", "w.S=fmt.Sprintf(w.S,big.NewInt(1))", "may print an address"},
		{"formatter escaped", "", "w.S=fmt.Sprintf(\"%%p %d\",big.NewInt(1))", ""},
		{"printed NaN keys", "", "z:=float64(w.N-w.N);n:=z/z;w.S=fmt.Sprint(map[float64]int{n:1,n:2})", "map key"},
		{"printed complex keys", "type key struct{ C [1]complex64 }", "w.S=fmt.Sprint([]map[key]int{{}})", "map key"},
		{"printed interface keys", "", "w.S=fmt.Sprint(map[any]int{1:1})", "map key"},
		{"printed ordered keys", "type key struct{ A [1]string; B bool }", "w.S=fmt.Sprint(map[key]int{{}:1})", ""},
		{"map order", "", "for k := range map[int]bool{1: true, 2: true} { w.N = k }", "map iteration in random order"},
		{"map keys", "", "for k := range maps.Keys(map[int]bool{1: true}) { w.N = k }", "call of maps.Keys"},
		{"unsafe", "", "p := unsafe.Pointer(&w.N); *(*int)(p) = 1", "value of type unsafe.Pointer"},
		{"no body", "func outside()", "outside()", "without a Go body"},

		{"fields", "", "w.N++; w.S += \"x\"; w.A[1] = w.N", ""},
		{"locals", "", "p := &w.A[0]; defer func() { *p++ }(); if w.N > 0 { return }; var l []int; l = append(l, 1, 2); clear(l); w.N = max(len(l), 1)", ""},
		{"helpers", "func (w *World) add(n int) { w.N += n }\nfunc twice[T ~int](v T) T { return v * 2 }", "w.add(twice(2)); f := w.add; f(1)", ""},
		{"recursion", "func fact(n int) int { if n < 2 { return 1 }; return n * fact(n-1) }", "w.N = fact(4)", ""},
		{"constants", "const huge = 1 << 40\ntype kind int\nconst ( first kind = iota; second )", "w.N = int(second) + len(w.A) + huge>>40 + int(unsafe.Sizeof(w.N)); w.S = time.Kitchen", ""},
		{"shadowed variable", "var total int", "total := 1; w.N = total", ""},
		{"unused variable", "var total int\nfunc bump() { total++ }", "w.N++", ""},
		{"pure packages", "", "s := strings.Split(\"b,a\", \",\"); slices.Sort(s); w.S = strings.Join(s, \"\") + strconv.Itoa(w.N) + fmt.Sprintf(\"%d\", w.N); w.N = bits.OnesCount(uint(w.N))", ""},
		{"callback", "", "s := []int{2, 1}; slices.SortFunc(s, cmp.Compare[int]); sort.Slice(s, func(i, j int) bool { return s[i] < s[j] }); w.S = strings.Map(unicode.ToUpper, w.S)", ""},
		{"errors", "", "_, err := strconv.Atoi(w.S); if errors.Is(err, strconv.ErrSyntax) { w.N++ } else if err != nil { panic(err) }", ""},
		{"foreign tables", "", "if unicode.Is(unicode.Han, 'x') || unicode.In('x', unicode.Latin, unicode.Scripts[\"Han\"]) || unicode.In('x', unicode.GraphicRanges...) { w.N++ }", ""},
		{"foreign table data", "", "w.N = int(unicode.Upper.R16[0].Lo) + len(unicode.Upper.R16) + int(unicode.CaseRanges[1].Delta[0]); r := unicode.Upper.R16[0]; r.Lo++; for _, r := range unicode.Upper.R16 { w.N += int(r.Hi) }", ""},
		{"foreign special case", "", "w.N = int(unicode.TurkishCase.ToUpper('i')); w.S = strings.ToUpperSpecial(unicode.TurkishCase, w.S)", ""},
		{"foreign names", "", "w.S = unicode.CategoryAliases[\"Letter\"]", ""},
		{"foreign error", "", "err := strconv.ErrRange; w.S = err.Error() + strconv.ErrSyntax.Error(); if err == strconv.ErrRange { w.N++ }", ""},
		{"printed values", "type card struct{ N int; l []string; m map[string]bool }", "w.S = fmt.Sprint(w.N, w.S, w.A, *w, card{}, []card{{}}, 1.5, []byte(w.S))", ""},
		{"printed pointers to values", "type card struct{ N int }", "w.S = fmt.Sprint(w, &card{}, &w.A, &[]int{1}, &map[int]int{1: 1})", ""},
		{"printed any with a value", "", "var x any = w.N; w.S = fmt.Sprint(x, []any{1, w.S})", ""},
		{"printed helper with values", "func show(format string, args ...any) string { return fmt.Sprintf(\"[\"+format+\"]\", args...) }", "p := &w.N; *p++; w.S = show(\"%d %v\", *p, w.A)", ""},
		{"printed generic helper with values", "func show[T any](v T) string { return fmt.Sprint(v) }", "p := &w.N; *p++; w.S = show(w.N) + show([]string{w.S})", ""},
		{"printed any beside pointers", "type card struct{ p *int }\nfunc bump(p *int) { *p++ }", "p := &w.N; c := &card{p}; d := card{p: p}; l := []*int{p}; bump(c.p); bump(d.p); bump(l[0]); var x any = w.N; w.S = fmt.Sprint(x)", ""},
		{"printed error", "", "_, err := strconv.Atoi(w.S); if err != nil { w.S = fmt.Sprintf(\"%v %s %q\", err, err, []error{err}); w.S = fmt.Errorf(\"%w\", err).Error() }", ""},
		{"printed own error", "type bad struct{ at *int }\nfunc (b *bad) Error() string { return \"bad\" }", "var err error = &bad{&w.N}; w.S = fmt.Sprint(err, &bad{&w.N}, []*bad{{}})", ""},
		{"printed String of an embedded struct", "type one struct{ p *int }\nfunc (o one) String() string { return \"\" }\ntype inner struct{ O one }\ntype card struct{ inner }", "w.S = fmt.Sprint(card{})", ""},
		{"printed Format", "", "w.S = fmt.Sprintf(\"%d\", big.NewInt(int64(w.N)))", ""},
		{"printed type", "", "w.S = fmt.Sprintf(\"%T %5.2f%% %*d\", w, 1.5, 3, w.N)", ""},
		{"builder", "", "var b strings.Builder; b.WriteString(w.S); fmt.Sprint(w.N); w.S = b.String()", ""},
		{"iterator", "", "for v := range slices.Values([]int{1, 2}) { w.N += v }", ""},
		{"map", "", "m := map[int]int{1: 2}; m[2]++; delete(m, 1); w.N = m[2]", ""},
		{"own String", "type one int\nfunc (o one) String() string { return strconv.Itoa(int(o)) }", "w.S = fmt.Sprint(one(1))", ""},
		{"interface over a quiet type", "type adder interface{ add() int }\ntype one struct{}\nfunc (one) add() int { return 1 }", "var i adder = one{}; w.N = i.add()", ""},
		{"duration", "", "d := time.Duration(w.N) * time.Second; w.S = d.String()", ""},
		{"control flow", "", "loop: for i := 0; ; i++ { switch { case i > 3: break loop; case i == 1: continue; default: w.N++ } }; switch v := any(w.N).(type) { case int: w.N = v }", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := compile("actor.go", []byte(`package demo
import ("cmp"; "errors"; "fmt"; "maps"; "math/big"; "math/bits"; "math/rand"; "os"; "slices"; "sort"; "strconv"; "strings"; "sync"; "sync/atomic"; "time"; "unicode"; "unsafe")
import "github.com/loov/schedtest"
type World struct{ N int; S string; A [3]int }
//schedtest:actor
func Run(a *schedtest.Actor, w *World){ a.Step("x"); w.work() }
var _ = []any{cmp.Compare[int], errors.New, fmt.Sprint, maps.Keys[map[int]int], big.NewInt, bits.Len, rand.Int, os.Exit, slices.Sort[[]int], sort.Ints, strconv.Itoa, strings.Map, new(sync.Mutex), atomic.AddInt64, time.Now, unicode.ToUpper, unsafe.Sizeof(0)}

`+tt.decl+"\n//schedtest:atomic\nfunc (w *World) work() { "+tt.body+" }\n"))
			if tt.want == "" && err != nil || tt.want != "" && (err == nil || !strings.HasPrefix(err.Error(), "actor.go:") || !strings.Contains(err.Error(), tt.want)) {
				t.Errorf("got %v, want %q", err, tt.want)
			}
		})
	}
}

// TestAtomicForeignCalls checks callbacks on imported values. Even a
// constant or a field of an ordinary struct can have a stateful method.
func TestAtomicForeignCalls(t *testing.T) {
	for _, tt := range []struct{ name, body, want string }{
		{"interface", "var x fmt.Stringer = other.Key(w.N); w.S=x.String()", "Key.String"},
		{"constant", "var x fmt.Stringer = other.Key(1); w.S=x.String()", "Key.String"},
		{"interface method value", "var x fmt.Stringer = alias(0); f:=x.String; w.S=f()", "Key.String"},
		{"helper", "w.S=show(other.Key(w.N))", "Key.String"},
		{"generic", "w.S=describe(other.Key(w.N))", "Key.String"},
		{"format", "w.S=fmt.Sprint(other.Key(w.N))", "Key.String"},
		{"format interface", "var x any = other.Key(0); w.S=fmt.Sprint(x)", "Key.String"},
		{"format helper", "w.S=wrap(other.Key(0))", "Key.String"},
		{"format pointer", "x:=other.Key(0); func(){w.S=fmt.Sprint(&x)}()", "Key.String"},
		{"format field", "for range 2 {w.S=fmt.Sprint(other.Box{})}", "Key.String"},
		{"format slice", "w.S=fmt.Sprint([]other.Key{1})", "Key.String"},
		{"error method", "w.S=fmt.Sprint(other.Err(1))", "Err.Error"},
		{"error hook", "_=errors.Is(other.Err(2),other.Err(1))", "other.Err."},
		{"promoted through interface", "x:=struct{error}{other.Err(w.N)}; w.S=fmt.Sprint(x)", "Err.Error"},
		{"generic receiver", "var b KeyBox; w.S=b.text()", "Key.String"},
		{"format panic callback", "w.S=fmt.Sprint(card(w.N))", "Key.String"},
		{"plain arithmetic", "w.N=int(other.Key(w.N)+1)", ""},
		{"permitted", "var x fmt.Stringer=time.Duration(w.N);w.S=x.String()+fmt.Sprint(x)", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			overlayModule(t, map[string]string{
				"other/other.go": `package other
import "strconv"
var n int
type Key int
type Box struct{ Key Key }
func (Key) String() string { n++; return strconv.Itoa(n) }
type Err int
func (Err) Error() string { n++; return strconv.Itoa(n) }
func (Err) Is(error) bool { n++; return n==1 }
`,
				"actor.go": `package demo
import ("errors"; "fmt"; "time"; "example.test/overlay/other"; "github.com/loov/schedtest")
var _ = errors.New
var _ = time.Second
type World struct{ N int; S string }
type Display[T fmt.Stringer] struct { key T }
func (x Display[T]) text() string { return x.key.String() }
type KeyBox = Display[other.Key]
type card int
func(c card) String() string { panic(other.Key(c)) }
type alias = other.Key
func show(x fmt.Stringer) string { return x.String() }
func describe[T fmt.Stringer](x T) string { return x.String() }
func wrap(x any) string { return fmt.Sprint(x) }
//schedtest:actor
func Run(a *schedtest.Actor,w *World){a.Step("x");w.work()}
//schedtest:atomic
func(w *World) work(){ ` + tt.body + ` }
`,
			})
			err := (Options{}).Generate(".", DefaultOutput)
			if tt.want == "" && err != nil || tt.want != "" && (err == nil || !strings.Contains(err.Error(), "actor.go:") || !strings.Contains(err.Error(), tt.want)) {
				t.Errorf("got %v, want %q", err, tt.want)
			}
		})
	}
}
