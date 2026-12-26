package contract

import (
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const randomHeader = `package main
import("container/list";"context";"encoding/json";"fmt";"io";"reflect";"slices";"sort";"strconv";"sync";"sync/atomic")
var _ list.List;var _ context.Context;var _=json.Valid;var _ fmt.Stringer;var _ io.Reader;var _=reflect.DeepEqual;var _=slices.Sort[[]int];var _=sort.Ints;var _=strconv.Itoa;var _ atomic.Int32
type box struct{mu sync.Mutex;a,b []int;n int}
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
func randomBody(rnd *rand.Rand, typ string, starts, ends []string) string {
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

// A real run tells whether a body changes the slice or releases the
// mutex. The check must refuse the ensures whenever it does.
func TestRandomGuards(t *testing.T) {
	const count = 400
	rnd := rand.New(rand.NewSource(1))
	var bodies [2][]string
	for range count {
		bodies[0] = append(bodies[0], randomBody(rnd, "[]int", []string{"x.a", "x.a", "x.a[:1:2]", "x.b", "slices.Clone(x.a)"}, []string{
			"$E[0]++", "clear($E)", "copy($E,[]int{7})", "inc($E)", "defer inc($E)", "series($E).inc()", "var i incer=series($E);i.inc()",
			"_=append($E[:0],7)", "slices.Reverse($E[:2])", "sort.Sort(sort.IntSlice($E[:2]))", "sort.Sort(sort.Reverse(sort.IntSlice(append($E[:1],8))))",
			"reflect.Swapper($E[:2])(0,1)", "reflect.ValueOf($E).Index(0).SetInt(7)", "e:=$E;json.Unmarshal([]byte(\"[7]\"),&e)", "fmt.Sscan(\"7\",&$E[0])",
			"for i:=range $E{$E[i]=7}", "for i,p:=range [][]int{$E}{p[i]=7}", "f:=slices.Reverse[[]int];f($E[:2])",
			"_=$E[0]", "e:=$E;e=nil;_=e", "_=fmt.Sprint($E)", "_=slices.Contains($E,1)", "_,_=json.Marshal($E)", "_=append($E[:0:0],7)", "sort.Ints(slices.Clone($E))",
		}))
		bodies[1] = append(bodies[1], randomBody(rnd, "act", []string{"act(x.mu.Unlock)", "act(func(){x.mu.Unlock()})", "act(func(){x.n++})"}, []string{
			"$E()", "defer $E()", "use($E)", "func(){for range 1{$E()}}()", "io.WriteString($E,\"a\")", "fmt.Fprint($E,\"a\")", "_=fmt.Sprint($E)", "_=fmt.Sprint([]any{$E})",
			"_=fmt.Sprint(stringer{$E})", "sort.Sort($E)", "_=sort.IsSorted(sort.Reverse($E))", "json.Marshal($E)", "new(sync.Once).Do($E)", "sync.OnceFunc($E)()",
			"p:=sync.Pool{New:func()any{$E();return 1}};p.Get()", "io.MultiWriter(io.Discard,$E).Write(nil)", "slices.ContainsFunc(x.a[:1],func(int)bool{$E();return true})",
			"reflect.ValueOf($E).Call(nil)", "reflect.ValueOf($E).MethodByName(\"Len\").Call(nil)", "fmt.Stringer.String($E)",
			"_=$E", "x.b=nil;_=holder[act]{A:$E}", "_=func(){$E()}", "l:=list.New();l.PushBack($E)", "_=$E!=nil",
		}))
	}

	var src strings.Builder
	src.WriteString(randomHeader)
	for kind, bodies := range bodies {
		for i, body := range bodies {
			fmt.Fprintf(&src, "func(x *box) f%d_%d(){%s}\n", kind, i, body)
		}
	}
	src.WriteString("func main(){\n")
	for kind, bodies := range bodies {
		for i := range bodies {
			fmt.Fprintf(&src, "{x:=&box{a:[]int{2,1},b:[]int{4,3}};x.mu.Lock();x.f%d_%d();", kind, i)
			if kind == 0 {
				src.WriteString("fmt.Print(b2i(!slices.Equal(x.a,[]int{2,1})))}\n")
			} else {
				src.WriteString("fmt.Print(b2i(x.mu.TryLock()))}\n")
			}
		}
	}
	src.WriteString("}\nfunc b2i(b bool)int{if b{return 1};return 0}\n")
	name := filepath.Join(t.TempDir(), "main.go")
	if err := os.WriteFile(name, []byte(src.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "run", name)
	cmd.Env = append(os.Environ(), "GOFLAGS=")
	out, err := cmd.CombinedOutput()
	if err != nil || len(out) != 2*count {
		t.Fatalf("%v: %.2000s", err, out)
	}

	accepted := 0
	for kind, bodies := range bodies {
		for i, body := range bodies {
			// The first kind reads the slice after an unlock. The second
			// one writes the field and leaves the unlock to the body.
			test := "//schedtest:ensures x.a[0]==1\nfunc(x *box) f(){x.mu.Lock();" + body + ";x.mu.Unlock()}\n"
			if kind == 1 {
				test = "//schedtest:ensures x.n>0\nfunc(x *box) f(){x.n++;" + body + "}\n"
			}
			code := randomHeader + test
			_, err := rewrite(t, "", code)
			if err != nil && !strings.Contains(err.Error(), "a lock guards it") {
				t.Fatal(err)
			}
			if err == nil {
				accepted++
				if out[kind*count+i] == '1' {
					t.Errorf("accepted, but the read after the unlock depends on other actors:\n%s", test)
				}
			}
		}
	}
	// Refusing everything would pass the test as well.
	if accepted < count/4 {
		t.Errorf("accepted only %d of %d", accepted, 2*count)
	}
	t.Logf("accepted %d of %d", accepted, 2*count)
}
