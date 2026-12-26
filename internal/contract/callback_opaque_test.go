package contract

import (
	"strings"
	"testing"
)

// A function of an unknown package can change what a library hands to it,
// and so can the methods of a type from there.
func TestForeignCallbacks(t *testing.T) {
	const box = `package p
import("sync";"sort";"slices";"maps";"container/heap";"iter";"foreign")
var _=sort.Sort;var _=slices.Sort[[]int];var _=maps.Keys[map[int]int];var _=heap.Init;var _ iter.Seq[int];var _=foreign.Count
type box struct{mu sync.Mutex;a,b []int;rows,more [][]int;m map[int][]int}
type wrap struct{*foreign.ByKey}
type hidden struct{sort.Interface}
type local struct{items,order []int}
func(l local) Len()int{return len(l.order)}
func(l local) Less(i,j int)bool{return l.items[l.order[i]]<l.items[l.order[j]]}
func(l local) Swap(i,j int){l.order[i],l.order[j]=l.order[j],l.order[i]}
func(l *local) Push(any){}
func(l *local) Pop()any{return nil}
type moved struct{items []int}
func(l moved) Len()int{return len(l.items)}
func(l moved) Less(i,j int)bool{return false}
func(l moved) Swap(i,j int){l.items[i]=1}
func use(f func([]int)bool,x []int){f(x)}
func quiet([]int)bool{return true}
`
	for _, tt := range []struct {
		cond, params, code string
		want               bool
	}{
		{"x.a[0]==1", "", "heap.Init(&foreign.ByKey{Items:x.a})", true},
		{"x.a[0]==1", "", "SORT(&foreign.ByKey{Items:x.a})", true},
		{"x.a[0]==1", "", "k:=&foreign.ByKey{};k.Items=x.a;SORT(k)", true},
		{"x.a[0]==1", "", "SORT(sort.Reverse(&foreign.ByKey{Items:x.a}))", true},
		{"x.a[0]==1", "", "var s sort.Interface=&foreign.ByKey{Items:x.a};func(){SORT(s)}()", true},
		{"x.a[0]==1", "", "f:=SORT;f(&foreign.ByKey{Items:x.a})", true},
		{"x.a[0]==1", "", "SORT(wrap{&foreign.ByKey{Items:x.a}})", true},
		{"x.a[0]==1", "", "SORT(&wrap{&foreign.ByKey{Items:x.a}})", true},
		{"x.a[0]==1", "", "heap.Init(&wrap{&foreign.ByKey{Items:x.a}})", true},
		{"x.a[0]==1", "", "SORT(hidden{&foreign.ByKey{Items:x.a}})", true},
		{"x.rows[0][0]==1", "", "SORT(foreign.Rows(x.rows))", true},
		{"x.a[0]==1", "", "SORT(foreign.Rows([][]int{x.a}))", true},
		{"x.a[0]==1", "", "SORT(sort.IntSlice(x.a))", true},
		{"x.a[0]==1", "", "SORT(moved{x.a})", true},
		{"x.a[0]==1", "s sort.Interface", "SORT(s)", false},
		{"x.b[0]==1", "", "SORT(&foreign.ByKey{Items:x.a})", false},
		{"len(x.a)==1", "", "SORT(&foreign.ByKey{Items:x.a})", false},
		// The methods of the program show what they change.
		{"x.a[0]==1", "", "SORT(local{x.a,x.b})", false},
		{"x.a[0]==1", "", "SORT(&local{x.a,x.b})", false},
		{"x.b[0]==1", "", "SORT(local{x.a,x.b})", true},
		{"x.a[0]==1", "", "heap.Init(&local{x.a,x.b})", false},

		{"x.a[0]==1", "", "slices.ContainsFunc([][]int{x.a},foreign.Clear)", true},
		{"x.rows[0][0]==1", "", "slices.ContainsFunc(x.rows,foreign.Clear)", true},
		{"x.rows[0][0]==1", "", "slices.IndexFunc(x.rows,foreign.Clear)", true},
		{"x.rows[0][0]==1", "", "f:=foreign.Clear;slices.ContainsFunc(x.rows,f)", true},
		{"x.rows[0][0]==1", "", "f:=slices.ContainsFunc[[][]int];f(x.rows,foreign.Clear)", true},
		{"x.rows[0][0]==1", "", "slices.DeleteFunc(x.rows,foreign.Clear)", true},
		{"x.rows[0][0]==1", "", "slices.DeleteFunc(slices.Clone(x.rows),foreign.Clear)", true},
		{"x.rows[0][0]==1", "", "slices.SortFunc(slices.Clone(x.rows),foreign.Compare)", true},
		{"x.rows[0][0]==1", "", "slices.MinFunc(x.rows,foreign.Compare)", true},
		{"x.rows[0][0]==1", "", "slices.IsSortedFunc(x.rows,foreign.Compare)", true},
		{"x.rows[0][0]==1", "", "slices.CompareFunc(x.rows,x.more,foreign.Compare)", true},
		{"x.more[0][0]==1", "", "slices.CompareFunc(x.rows,x.more,foreign.Compare)", true},
		{"x.a[0]==1", "", "slices.BinarySearchFunc(x.more,x.a,foreign.Compare)", true},
		{"x.rows[0][0]==1", "", "slices.SortedFunc(slices.Values(x.rows),foreign.Compare)", true},
		{"x.m[0][0]==1", "", "maps.EqualFunc(x.m,x.m,func(a,b []int)bool{return foreign.Clear(a)})", true},
		{"x.rows[0][0]==1", "f func([]int)bool", "slices.ContainsFunc(x.rows,f)", true},
		{"x.rows[0][0]==1", "f func([]int)bool", "f(x.rows[0])", true},
		{"x.rows[0][0]==1", "", "slices.ContainsFunc(x.rows,quiet)", false},
		{"x.rows[0][0]==1", "", "slices.ContainsFunc(x.more,foreign.Clear)", false},
		{"x.more[0][0]==1", "", "slices.BinarySearchFunc(x.more,1,func([]int,int)int{return 0})", false},
		{"len(x.rows)==1", "", "slices.ContainsFunc(x.rows,foreign.Clear)", false},
	} {
		sorts := []string{"sort.Sort"}
		if strings.Contains(tt.code, "SORT") {
			sorts = append(sorts, "sort.Stable")
		}
		for _, sort := range sorts {
			code := strings.ReplaceAll(tt.code, "SORT", sort)
			t.Run(tt.cond+" "+code, func(t *testing.T) {
				checkGuardSource(t, box+"//schedtest:ensures "+tt.cond+"\nfunc(x *box) f("+tt.params+"){x.mu.Lock();"+code+";x.mu.Unlock()", tt.want)
			})
		}
	}
}

// The same goes for a lock behind an element.
func TestForeignCallbackUnlocks(t *testing.T) {
	const box = `package p
import("sync";"slices";"sort";"foreign")
var _=slices.Sort[[]int];var _=sort.Sort;var _=foreign.Count
type box struct{mu sync.Mutex;n int;all []*box;o sync.Once}
func(x *box) Release(){x.mu.Unlock()}
type releaser=foreign.Releaser
type calm struct{}
func(calm) Release(){}
`
	for code, want := range map[string]bool{
		"slices.ContainsFunc(x.all,func(y *box)bool{return foreign.Release(y)})":      true,
		"slices.ContainsFunc([]releaser{x},foreign.Release2)":                         true,
		"slices.ContainsFunc([]*sync.Mutex{&x.mu},foreign.Drop)":                      true,
		"f:=foreign.Drop;slices.ContainsFunc([]*sync.Mutex{&x.mu},f)":                 true,
		"slices.ContainsFunc([]calm{{}},foreign.Any[calm])":                           false,
		"slices.ContainsFunc([]int{1},foreign.Any[int])":                              false,
		"slices.ContainsFunc([]calm{{}},func(c calm)bool{return foreign.Release(c)})": false,
	} {
		t.Run(code, func(t *testing.T) {
			checkGuardSource(t, box+"//schedtest:ensures x.n>0\nfunc(x *box) f(){x.n++;"+code, want)
		})
	}
}
