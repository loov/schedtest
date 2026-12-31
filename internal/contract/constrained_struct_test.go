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

func TestLiteralIntersection(t *testing.T) {
	const shape = "~struct{a []int}"
	for _, terms := range []string{
		"~struct{} | " + shape + "; " + shape,
		shape + "; ~struct{} | " + shape,
		"~[]int | " + shape + "; " + shape + " | ~map[int]int",
		"interface{~struct{} | " + shape + "}; " + shape,
	} {
		for _, lit := range []string{"T{s}", "T{a:s}"} {
			src := "type view struct{a []int};func wrap[T interface{" + terms + "}](s []int)T{return " + lit + "}\n" + guardedSlice + "v:=wrap[view](x.a);"
			checkGuard(t, src+"clear(v.a);x.mu.Unlock()", true)
			checkGuard(t, src+"v.a=nil;_=v;x.mu.Unlock()", false)
		}
	}
}
