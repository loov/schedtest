package contract

import (
	"strings"
	"testing"
)

func TestCollectionCallbackFields(t *testing.T) {
	const rows = "[][]int{x.a,x.a}"
	const cmp = "func(a,b []int)int{clear(b);return 0}"
	const pred = "func(a []int)bool{clear(a);return false}"
	const equal = "func(a,b []int)bool{clear(b);return false}"
	const m = "map[int][]int{1:x.a}"
	for _, tt := range []struct{ name, pre, code string }{
		{"sort", "", "slices.SortFunc(" + rows + "," + cmp + ")"},
		{"compact", "", "slices.CompactFunc(" + rows + "," + equal + ")"},
		{"delete", "", "slices.DeleteFunc(" + rows + "," + pred + ")"},
		{"contains", "", "slices.ContainsFunc(" + rows + "," + pred + ")"},
		{"compare", "", "slices.CompareFunc([][]int{{1}}," + rows + "," + cmp + ")"},
		{"search", "", "slices.BinarySearchFunc([][]int{{1}},x.a," + cmp + ")"},
		{"alias", "", "f:=slices.SortFunc[[][]int];cmp:=" + cmp + "; f(" + rows + ",cmp)"},
		{"generic", "func cmp[T ~[]int](a,b T)int{clear(a);return 0}\n", "slices.SortStableFunc(" + rows + ",cmp[[]int])"},
		{"map", "", "maps.DeleteFunc(" + m + ",func(k int,v []int)bool{clear(v);return false})"},
		{"map compare", "", "maps.EqualFunc(map[int][]int{1:{1}}," + m + "," + equal + ")"},
		{"sorted", "", "slices.SortedFunc(slices.Values(" + rows + ")," + cmp + ")"},
		{"sorted helper", "func yield(a []int)func(func([]int)bool){return func(f func([]int)bool){f(a);f(a)}}\n", "slices.SortedStableFunc(yield(x.a)," + cmp + ")"},
		{"explicit yield", "", "slices.Values(" + rows + ")(" + pred + ")"},
		{"explicit alias", "", "f:=" + pred + ";seq:=slices.Values(" + rows + ");seq(f)"},
		{"indexed", "", "slices.All(" + rows + ")(func(i int,a []int)bool{clear(a);return true})"},
		{"pair", "", "maps.All(" + m + ")(func(i int,a []int)bool{clear(a);return true})"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			prefix := transferImports + tt.pre + guardedSlice
			checkGuardSource(t, prefix+tt.code+";x.mu.Unlock()", true)
			checkGuardSource(t, prefix+strings.ReplaceAll(tt.code, "x.a", "[]int{1}")+";x.mu.Unlock()", false)
		})
	}
	checkGuardSource(t, transferImports+guardedSlice+"slices.SortFunc([][]int{},nil);x.mu.Unlock()", false)
	const ptr = transferImports + "type box struct{mu sync.Mutex;p *int}\n//schedtest:ensures *x.p==1\nfunc(x *box) f(){x.mu.Lock();m:=map[*int]*int{x.p:new(int)};"
	checkGuardSource(t, ptr+"maps.DeleteFunc(m,func(k,v *int)bool{*k=1;return false});x.mu.Unlock()", true)
	checkGuardSource(t, ptr+"maps.DeleteFunc(m,func(k,v *int)bool{*v=1;return false});x.mu.Unlock()", false)
}
