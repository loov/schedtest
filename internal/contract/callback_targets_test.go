package contract

import "testing"

func TestAssertedCallbacks(t *testing.T) {
	const prefix = transferImports + guardedSlice + "var v any=slices.SortFunc[[]int];"
	const wide = "func(func(int,int,int))"
	for _, body := range []string{
		"v=func(cb func(int,int,int)){};v.(" + wide + ")(func(int,int,int){})",
		"v=func(cb func(int,int,int)){};switch f:=v.(type){case " + wide + ":f(func(int,int,int){})}",
		"v=func(a []int,cb func(int,int,int)){};v.(func([]int,func(int,int,int)))(x.a,func(int,int,int){})",
	} {
		checkGuardSource(t, prefix+body+";x.mu.Unlock()", false)
	}
	checkGuardSource(t, prefix+"v.(func([]int,func(int,int)int))(x.a,func(int,int)int{return 0});x.mu.Unlock()", true)
}

func TestForwardYield(t *testing.T) {
	for _, body := range []string{
		"slices.IndexFunc(rows,y)",
		"cb:=y;slices.ContainsFunc(rows,cb)",
		"slices.Values(rows)(y)",
		"cb:=y;iter:=slices.Values(rows);iter(cb)",
		"slices.All(rows)(func(_ int,v []int)bool{return y(v)})",
	} {
		src := transferImports + guardedSlice + "rows:=[][]int{x.a};seq:=func(y func([]int)bool){" + body + "};"
		checkGuardSource(t, src+"for s:=range seq{clear(s)};x.mu.Unlock()", true)
		checkGuardSource(t, src+"for s:=range seq{s=nil;_=s};x.mu.Unlock()", false)
	}
}
