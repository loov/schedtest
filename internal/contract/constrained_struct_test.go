package contract

import "testing"

func TestConstrainedStructReferences(t *testing.T) {
	for _, lit := range []string{"T{s}", "T{a:s}"} {
		const head = "type view struct{a []int};func wrap[T ~struct{a []int}](s []int)T{return "
		src := head + lit + "}\n" + guardedSlice + "v:=wrap[view](x.a);"
		checkGuard(t, src+"clear(v.a);x.mu.Unlock()", true)
		checkGuard(t, src+"v.a=nil;_=v;x.mu.Unlock()", false)
	}
}

func TestParameterizedStructFields(t *testing.T) {
	const pre = "type view struct{a []int};func wrap[T ~struct{a []E},E any](s []E)T{return T{a:s}}\n"
	checkGuard(t, pre+guardedSlice+"v:=wrap[view](x.a);clear(v.a);x.mu.Unlock()", true)
}
