package contract

import "testing"

func TestCopiedFieldReferences(t *testing.T) {
	const types = "type view struct{a,b []int};type box struct{mu sync.Mutex;s view}\n"
	const method = "//schedtest:ensures x.s.a[0]==1\nfunc(x *box) f(){x.mu.Lock();"
	for _, init := range []string{"s:=x.s", "v:=x.s;s:=v", "v:=x.s;s:=&v", "s:=func()view{return x.s}()", "s:=copyOf(x.s)", "s:=struct{a,b []int}(x.s)"} {
		src := types + "func copyOf[T any](v T)T{return v}\n" + method + init + ";"
		checkGuard(t, src+"clear(s.a);x.mu.Unlock()", true)
		checkGuard(t, src+"s.a=nil;clear(s.b);x.mu.Unlock()", false)
	}
	checkGuard(t, types+"func clearView(s view){clear(s.a)}\n"+method+"clearView(x.s);x.mu.Unlock()", true)
	checkGuard(t, types+method+"for _,s:=range []view{x.s}{s.a[0]++};x.mu.Unlock()", true)
}

func TestCopiedPartStorage(t *testing.T) {
	for _, tt := range []struct{ field, read, write, replace string }{
		{"m map[int]int", "m[0]", "s.m[0]++", "s.m=nil"},
		{"p *int", "p", "*s.p=1", "s.p=nil"},
		{"v struct{a []int}", "v.a[0]", "clear(s.v.a)", "s.v.a=nil"},
		{"rows [1][]int", "rows[0][0]", "clear(s.rows[0])", "s.rows[0]=nil"},
	} {
		src := "type box struct{mu sync.Mutex;s struct{" + tt.field + "}}\n//schedtest:ensures x.s." + tt.read + "==x.s." + tt.read + "\nfunc(x *box) f(){x.mu.Lock();s:=x.s;"
		checkGuard(t, src+tt.write+";x.mu.Unlock()", true)
		checkGuard(t, src+tt.replace+";_=s;x.mu.Unlock()", false)
	}
}
