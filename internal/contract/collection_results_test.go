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

func TestLocalSliceTransfer(t *testing.T) {
	const prefix = transferImports + guardedSlice + "a:=[][]int{{1}};src:=[][]int{x.a};"
	for _, tt := range []struct{ init, set, call string }{
		{"dst:=a[:0:0];", "a[:0]", "_=append(dst,src...)"},
		{"dst:=a[:0];", "a", "copy(dst,src)"},
		{"dst:=src[:0];", "src", "copy(a,dst)"},
	} {
		src := prefix + tt.init
		checkGuardSource(t, src+tt.call+";clear(a[0]);x.mu.Unlock()", false)
		checkGuardSource(t, src+"for range 1{dst="+tt.set+"};"+tt.call+";clear(a[0]);x.mu.Unlock()", true)
	}
}

func TestFreshResults(t *testing.T) {
	for _, tt := range []struct {
		name, expr string
		shared     bool
	}{
		{"grow", "slices.Grow(x.a[:1:1],1)", false},
		{"clip", "slices.Grow(slices.Clip(x.a),2)", false},
		{"spare", "slices.Grow(x.a,1)", true},
		{"zero", "slices.Grow(x.a[:1:1],0)", true},
		{"sequence", "slices.AppendSeq(x.a[:0:0],slices.Values([]int{1}))", false},
		{"sequence local", "slices.AppendSeq(x.a[:0:0],slices.Values(a))", false},
		{"sequence spare", "slices.AppendSeq(x.a[:0],slices.Values(a))", true},
		{"sequence empty", "slices.AppendSeq(x.a[:1:1],slices.Values([]int{}))", true},
		{"sequence unknown", "slices.AppendSeq(x.a[:1:1],slices.Values(x.a))", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			checkGuardSource(t, transferImports+guardedSlice+"a:=[]int{1};_=a;s:="+tt.expr+";clear(s);x.mu.Unlock()", tt.shared)
		})
	}
	checkGuardSource(t, transferImports+guardedSlice+"rows:=[][]int{x.a};b:=slices.Grow(rows[:1:1],1);clear(b[0]);x.mu.Unlock()", true)
}

func TestEmptyEdits(t *testing.T) {
	for _, expr := range []string{
		"slices.Insert(x.a,0)",
		"slices.Insert(x.a,0,[]int{}...)",
		"slices.Delete(x.a,0,0)",
		"slices.Replace(x.a,0,0)",
		"slices.Replace(x.a,1,1,[]int{}...)",
	} {
		src := transferImports + guardedSlice + "s:=" + expr + ";"
		checkGuardSource(t, src+"_=s;x.mu.Unlock()", false)
		checkGuardSource(t, src+"clear(s);x.mu.Unlock()", true)
	}
	for _, expr := range []string{"slices.Insert(x.a,0,1)", "slices.Delete(x.a,0,1)", "slices.Replace(x.a,0,1)"} {
		checkGuardSource(t, transferImports+guardedSlice+"_="+expr+";x.mu.Unlock()", true)
	}
}
