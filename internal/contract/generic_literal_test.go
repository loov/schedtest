package contract

import "testing"

func TestGenericCollectionLiteral(t *testing.T) {
	for _, typ := range []string{"[][]int", "[1][]int", "map[int][]int"} {
		for _, constraint := range []string{"~" + typ, "interface{~struct{} | ~" + typ + "; ~" + typ + "}"} {
			start := "func write[S " + constraint + "](a []int){ rows:=S{0:a};"
			end := "}\n" + guardedSlice + "write[" + typ + "](x.a);x.mu.Unlock()"
			checkGuard(t, start+"clear(rows[0])"+end, true)
			checkGuard(t, start+"rows[0]=nil;_=rows"+end, false)
		}
	}
}
