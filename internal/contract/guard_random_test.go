package contract

import (
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const randomHeader = `package main
import("bytes";"container/list";"context";"encoding/json";"fmt";"io";"iter";"reflect";"slices";"sort";"strconv";"sync";"sync/atomic")
var _=bytes.Lines;var _ iter.Seq[int];var _ list.List;var _ context.Context;var _=json.Valid;var _ fmt.Stringer;var _ io.Reader;var _=reflect.DeepEqual;var _=slices.Sort[[]int];var _=sort.Ints;var _=strconv.Itoa;var _ atomic.Int32
type box struct{mu sync.Mutex;a,b []int;n int;s,t []byte;p,q *int64;own *Store}
type Store struct{mu sync.Mutex;n int}
func(s *Store) unlock(){s.mu.Unlock()}
func(s *Store) Release(){s.unlock()}
func release(l sync.Locker){l.Unlock()}
func locked()*Store{s:=new(Store);s.mu.Lock();return s}
var hits int
type holder[T any] struct{A,b T;next *holder[T]}
type series []int
func(s series) inc(){s[0]++}
type incer interface{inc()}
type act func()
func(f act) Write(p []byte)(int,error){f();return len(p),nil}
func(f act) String()string{f();return ""}
func(f act) Len()int{f();return 1}
func(f act) Less(i,j int)bool{return false}
func(f act) Swap(i,j int){}
func(f act) MarshalText()([]byte,error){f();return nil,nil}
type stringer struct{F act}
func id[T any](v T)T{return v}
func pair[T any](v T)(int,T){return 0,v}
func store[T any](p *T,v T){*p=v}
func inc(s []int){s[0]++}
func use(f func()){f()}
`

// randomStores holds the variables that lead to a lock, by the expression
// that uses them. The check sees only those of the body, so that none of
// them hides that it misses another.
var randomStores = map[string]string{
	"own":      "var Default *Store\n",
	"app.":     "var app=struct{in struct{store *Store}}{}\n",
	"shards[":  "var shards []*Store\n",
	"byName[":  "var byName map[string]*Store\n",
	"current.": "var current atomic.Pointer[Store]\n",
}

// carriers lead a value $E of type $T to a new variable $V, some through a
// copy that no longer shares its storage.
var carriers = []string{
	"$V:=$E",
	"var $V $T;p:=&$V;*p=$E",
	"var $V $T;store(&$V,$E)",
	"$V:=id($E)",
	"_,$V:=pair[$T]($E)",
	"h:=holder[$T]{A:$E};$V:=h.A",
	"h:=&holder[$T]{};h.b=$E;g:=*h;$V:=g.b",
	"h:=&holder[$T]{A:$E};h=&holder[$T]{next:h};$V:=h.next.A",
	"s:=[]$T{$E};$V:=s[0]",
	"s:=make([]$T,2);t:=s[1:];t[0]=$E;$V:=s[1]",
	"s:=append([]$T(nil),$E);$V:=s[len(s)-1]",
	"s:=map[int]$T{1:$E};$V:=s[1]",
	"var $V $T;for _,v:=range [2]$T{$E,$E}{$V=v}",
	"c:=make(chan $T,1);c<-$E;$V:=<-c",
	"$V:=func()$T{return $E}()",
	"get:=func()(r $T){defer func(){r=$E}();return};$V:=get()",
	"var i any=$E;$V:=i.($T)",
	"var $V $T;switch v:=any($E).(type){case $T:$V=v}",
	"var p atomic.Pointer[$T];w:=$E;p.Store(&w);$V:=*p.Load()",
	"l:=list.New();l.PushBack($E);$V:=l.Front().Value.($T)",
	"var m sync.Map;m.Store(1,$E);v,_:=m.Load(1);$V:=v.($T)",
	"$V:=context.WithValue(context.Background(),1,$E).Value(1).($T)",
	"$V:=reflect.ValueOf($E).Interface().($T)",
	"$V:=slices.Repeat([]$T{$E},2)[1]",
	"$V:=sync.OnceValue(func()$T{return $E})()",
}

// randomBody chains some carriers from start to one of the ends.
func randomBody(rnd *rand.Rand, typ string, carriers, starts, ends []string) string {
	pick := func(from []string) string { return from[rnd.Intn(len(from))] }
	var open, end strings.Builder
	value := pick(starts)
	for i := range rnd.Intn(4) {
		// Each step has a scope of its own for its helper variables.
		name := fmt.Sprintf("v%d", i)
		open.WriteString("{" + strings.NewReplacer("$E", value, "$V", name, "$T", typ).Replace(pick(carriers)) + ";_=" + name + ";")
		end.WriteString("}")
		value = name
	}
	return open.String() + "{" + strings.ReplaceAll(pick(ends), "$E", value) + "}" + end.String()
}

// partCarriers lead a part of a []byte on through an iterator.
var partCarriers = []string{
	"var $V $T;for v:=range bytes.Lines($E){$V=v}",
	"var $V $T;seq:=bytes.SplitSeq($E,nil);for v:=range seq{$V=v}",
	"$V:=slices.Collect(bytes.SplitAfterSeq($E,[]byte(\",\")))[0]",
	"$V:=slices.AppendSeq([]$T(nil),bytes.FieldsSeq($E))[0]",
	"next,stop:=iter.Pull(bytes.Lines($E));$V,_:=next();stop()",
	"next,stop:=iter.Pull(func(yield func($T)bool){yield($E)});$V,_:=next();stop()",
	"var $V $T;bytes.FieldsFuncSeq($E,func(rune)bool{return false})(func(v $T)bool{$V=v;return true})",
	"var $V $T;for v:=range slices.Chunk($E,2){$V=v;break}",
}

// randomKind describes the bodies for one way to miss a write or an
// unlock.
type randomKind struct {
	typ          string // of the value that the carriers lead on
	carriers     []string
	starts, ends []string
	setup, check string // statements before the call and the condition after it
	decl, test   string // of a function with body BODY, without and with a contract
}

var randomKinds = []randomKind{{
	// The body changes the slice, and the ensures reads it after an unlock.
	typ:      "[]int",
	carriers: carriers,
	starts:   []string{"x.a", "x.a", "x.a[:1:2]", "x.b", "slices.Clone(x.a)"},
	ends: []string{
		"$E[0]++", "clear($E)", "copy($E,[]int{7})", "inc($E)", "defer inc($E)", "series($E).inc()", "var i incer=series($E);i.inc()",
		"_=append($E[:0],7)", "slices.Reverse($E[:2])", "sort.Sort(sort.IntSlice($E[:2]))", "sort.Sort(sort.Reverse(sort.IntSlice(append($E[:1],8))))",
		"reflect.Swapper($E[:2])(0,1)", "reflect.ValueOf($E).Index(0).SetInt(7)", "e:=$E;json.Unmarshal([]byte(\"[7]\"),&e)", "fmt.Sscan(\"7\",&$E[0])",
		"for i:=range $E{$E[i]=7}", "for i,p:=range [][]int{$E}{p[i]=7}", "f:=slices.Reverse[[]int];f($E[:2])",
		"_=$E[0]", "e:=$E;e=nil;_=e", "_=fmt.Sprint($E)", "_=slices.Contains($E,1)", "_,_=json.Marshal($E)", "_=append($E[:0:0],7)", "sort.Ints(slices.Clone($E))",
	},
	setup: "x.mu.Lock()", check: "!slices.Equal(x.a,[]int{2,1})",
	decl: "func(x *box) NAME(){BODY}",
	test: "//schedtest:ensures x.a[0]==1\nfunc(x *box) f(){x.mu.Lock();BODY;x.mu.Unlock()}",
}, {
	// The body releases the mutex.
	typ:      "act",
	carriers: carriers,
	starts:   []string{"act(x.mu.Unlock)", "act(func(){x.mu.Unlock()})", "act(func(){x.n++})"},
	ends: []string{
		"$E()", "defer $E()", "use($E)", "func(){for range 1{$E()}}()", "io.WriteString($E,\"a\")", "fmt.Fprint($E,\"a\")", "_=fmt.Sprint($E)", "_=fmt.Sprint([]any{$E})",
		"_=fmt.Sprint(stringer{$E})", "sort.Sort($E)", "_=sort.IsSorted(sort.Reverse($E))", "json.Marshal($E)", "new(sync.Once).Do($E)", "sync.OnceFunc($E)()",
		"p:=sync.Pool{New:func()any{$E();return 1}};p.Get()", "io.MultiWriter(io.Discard,$E).Write(nil)", "slices.ContainsFunc(x.a[:1],func(int)bool{$E();return true})",
		"reflect.ValueOf($E).Call(nil)", "reflect.ValueOf($E).MethodByName(\"Len\").Call(nil)", "fmt.Stringer.String($E)",
		"_=$E", "x.b=nil;_=holder[act]{A:$E}", "_=func(){$E()}", "l:=list.New();l.PushBack($E)", "_=$E!=nil",
	},
	setup: "x.mu.Lock()", check: "x.mu.TryLock()",
	decl: "func(x *box) NAME(){BODY}",
	test: "//schedtest:ensures x.n>0\nfunc(x *box) f(){x.n++;BODY}",
}, {
	// The body writes through a part of the slice.
	typ:      "[]byte",
	carriers: slices.Concat(partCarriers, partCarriers, carriers),
	starts:   []string{"x.s", "x.s", "x.s[:2]", "x.t", "slices.Clone(x.s)"},
	ends: []string{
		"$E[0]=7", "clear($E)", "copy($E,\"c\")", "for l:=range bytes.Lines($E){l[0]=7}", "slices.Collect(bytes.SplitSeq($E,nil))[0][0]=7",
		"next,stop:=iter.Pull(bytes.Lines($E));l,_:=next();stop();l[0]=7", "bytes.Lines($E)(func(l []byte)bool{l[0]=7;return true})",
		"_=$E[0]", "for l:=range bytes.Lines($E){_=l[0]}", "_=slices.Collect(bytes.FieldsSeq($E))", "for l:=range bytes.Lines($E){l=nil;_=l}",
		"for l:=range bytes.Lines(bytes.Clone($E)){l[0]=7}", "next,stop:=iter.Pull(bytes.Lines($E));next();stop()",
	},
	setup: "x.mu.Lock()", check: "string(x.s)!=\"ab\"",
	decl: "func(x *box) NAME(){BODY}",
	test: "//schedtest:ensures x.s[0]==1\nfunc(x *box) f(){x.mu.Lock();BODY;x.mu.Unlock()}",
}, {
	// The body writes through a pointer, some with sync/atomic.
	typ:      "*int64",
	carriers: carriers,
	starts:   []string{"x.p", "x.p", "x.q", "new(int64)"},
	ends: []string{
		"atomic.AddInt64($E,1)", "atomic.StoreInt64($E,1)", "atomic.CompareAndSwapInt64($E,0,1)", "e:=$E;atomic.SwapInt64(e,1)", "add:=atomic.AddInt64;add($E,1)",
		"defer atomic.AddInt64($E,1)", "func(p *int64){atomic.AddInt64(p,1)}($E)", "*$E=1",
		"_=*$E", "_=atomic.LoadInt64($E)", "e:=$E;e=nil;_=e", "v:=*$E;atomic.AddInt64(&v,1)",
	},
	setup: "x.mu.Lock()", check: "*x.p!=0",
	decl: "func(x *box) NAME(){BODY}",
	test: "//schedtest:ensures *x.p==1\nfunc(x *box) f(){x.mu.Lock();BODY;x.mu.Unlock()}",
}, {
	// The body releases a lock that a package variable leads to. Main uses
	// one as the receiver, which the check has to consider.
	typ:      "*Store",
	carriers: carriers,
	starts:   []string{"own", "own", "app.in.store", "shards[0]", "byName[\"a\"]", "current.Load()", "locked()", "locked()", "x.own"},
	ends: []string{
		"$E.mu.Unlock()", "defer $E.mu.Unlock()", "$E.unlock()", "$E.Release()", "l:=&$E.mu;l.Unlock()", "release(&$E.mu)", "f:=$E.unlock;f()",
		"$E.n++", "_=$E", "_=func(){$E.unlock()}", "$E.mu.TryLock()",
	},
	setup: "Default,app.in.store,shards,byName=locked(),locked(),[]*Store{locked()},map[string]*Store{\"a\":locked()};current.Store(locked())",
	check: "Default.mu.TryLock()||app.in.store.mu.TryLock()||shards[0].mu.TryLock()||byName[\"a\"].mu.TryLock()||current.Load().mu.TryLock()",
	decl:  "func(own *Store) NAME(x *box){BODY}",
	test:  "//schedtest:ensures hits>0\nfunc(own *Store) Put(x *box){hits++;BODY}",
}}

// A real run tells whether a body changes the memory that the ensures
// reads or releases the lock. The check must refuse the ensures whenever
// it does.
func TestRandomGuards(t *testing.T) {
	const count = 400
	rnd := rand.New(rand.NewSource(1))
	bodies := make([][]string, len(randomKinds))
	for i, kind := range randomKinds {
		for range count {
			bodies[i] = append(bodies[i], randomBody(rnd, kind.typ, kind.carriers, kind.starts, kind.ends))
		}
	}

	var src, calls strings.Builder
	src.WriteString(randomHeader)
	for _, decl := range randomStores {
		src.WriteString(decl)
	}
	for i, kind := range randomKinds {
		for j, body := range bodies[i] {
			name := fmt.Sprintf("F%d_%d", i, j)
			src.WriteString(strings.NewReplacer("NAME", name, "BODY", body).Replace(kind.decl) + "\n")
			call := "x." + name + "()"
			if kind.typ == "*Store" {
				call = "Default." + name + "(x)"
			}
			fmt.Fprintf(&calls, "{x:=newBox();%s;%s;fmt.Print(b2i(%s))}\n", kind.setup, call, kind.check)
		}
	}
	src.WriteString("func newBox()*box{return &box{a:[]int{2,1},b:[]int{4,3},s:[]byte(\"ab\"),t:[]byte(\"cd\"),p:new(int64),q:new(int64),own:locked()}}\n")
	src.WriteString("func main(){\n" + calls.String() + "}\nfunc b2i(b bool)int{if b{return 1};return 0}\n")
	name := filepath.Join(t.TempDir(), "main.go")
	if err := os.WriteFile(name, []byte(src.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "run", name)
	cmd.Env = append(os.Environ(), "GOFLAGS=")
	out, err := cmd.CombinedOutput()
	if err != nil || len(out) != len(bodies)*count {
		t.Fatalf("%v: %.2000s", err, out)
	}

	for i, kind := range randomKinds {
		accepted, changed := 0, 0
		for j, body := range bodies[i] {
			test := strings.ReplaceAll(kind.test, "BODY", body) + "\n"
			for use, decl := range randomStores {
				if strings.Contains(body, use) {
					test = decl + test
				}
			}
			_, err := rewrite(t, "", randomHeader+test)
			if err != nil && !strings.Contains(err.Error(), "a lock guards it") {
				t.Fatal(err)
			}
			if out[i*count+j] == '1' {
				changed++
			}
			if err == nil {
				accepted++
				if out[i*count+j] == '1' {
					t.Errorf("accepted, but the read after the unlock depends on other actors:\n%s", test)
				}
			}
		}
		// Refusing everything would pass the test as well.
		if accepted < (count-changed)/4 {
			t.Errorf("%s: accepted only %d of %d correct ones", kind.typ, accepted, count-changed)
		}
		t.Logf("%s: accepted %d, %d of %d are correct", kind.typ, accepted, count-changed, count)
	}
}
