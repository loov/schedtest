package contract

import "testing"

func TestSelectedElements(t *testing.T) {
	for _, fn := range []string{"slices.MinFunc", "slices.MaxFunc"} {
		for _, start := range []string{fn + "(", "func(a [][]int, cmp func([]int,[]int) int)[]int{f:=" + fn + "[[][]int];return f(a,cmp)}("} {
			prefix := transferImports + guardedSlice + "s:=" + start + "[][]int{x.a},func(a,b []int)int{return 0});"
			checkGuardSource(t, prefix+"clear(s);x.mu.Unlock()", true)
			checkGuardSource(t, prefix+"s=nil;_=s;x.mu.Unlock()", false)
		}
	}
}
