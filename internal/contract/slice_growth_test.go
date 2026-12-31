package contract

import "testing"

func TestForcedGrowth(t *testing.T) {
	const prefix = transferImports + guardedSlice + "a:=make([][]int,1);a[0]=[]int{0};"
	for _, tt := range []struct{ name, start, end string }{
		{"insert", "slices.Insert(", ",0,x.a)"},
		{"replace", "slices.Replace(", ",0,0,x.a)"},
		{"sequence", "slices.AppendSeq(", ",slices.Values([][]int{x.a}))"},
		{"append", "append(", ",[][]int{x.a}...)"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			for _, dst := range []string{"a[:0:0]", "slices.Clip(a[:0])"} {
				src := prefix + "b:=" + tt.start + dst + tt.end + ";_=b;"
				checkGuardSource(t, src+"clear(a[0]);x.mu.Unlock()", false)
				checkGuardSource(t, src+"clear(b[0]);x.mu.Unlock()", true)
			}
			checkGuardSource(t, prefix+"b:="+tt.start+"a[:0]"+tt.end+";_=b;clear(a[0]);x.mu.Unlock()", true)
		})
	}
	checkGuardSource(t, prefix+"dst:=a[:0:0];slices.Insert(dst,0,x.a);clear(a[0]);x.mu.Unlock()", false)
	checkGuardSource(t, prefix+"dst:=a[:0:0];dst=a[:0];slices.Insert(dst,0,x.a);clear(a[0]);x.mu.Unlock()", true)
	checkGuardSource(t, prefix+"slices.Replace(a[:1:1],0,1,x.a);clear(a[0]);x.mu.Unlock()", true)
}

func TestForcedGrowthResult(t *testing.T) {
	for _, tt := range []struct {
		expr string
		want bool
	}{
		{"append(x.a[:0:0],[]int{1}...)", false},
		{"append(x.a[:1:1],make([]int,1)...)", false},
		{"append(x.a[:1:1],[]int{}...)", true},
		{"append(x.a[:1:1],x.a...)", true},
		{"slices.Insert(x.a[:1:1],0,1)", false},
		{"slices.Replace(slices.Clip(x.a),0,0,1)", false},
		{"slices.Replace(x.a[:1:1],0,1,1)", true},
	} {
		checkGuardSource(t, transferImports+guardedSlice+"s:="+tt.expr+";clear(s);x.mu.Unlock()", tt.want)
	}
	checkGuardSource(t, transferImports+guardedSlice+"a:=[][]int{x.a};b:=append(a[:1:1],[][]int{{1}}...);clear(b[0]);x.mu.Unlock()", true)
}

func TestConditionalGrowth(t *testing.T) {
	const prefix = transferImports + "var grow bool\n" + guardedSlice
	for _, tt := range []struct {
		init    string
		aliases bool
	}{
		{"var more []int; if grow {more=[]int{2}}", true},
		{"var more []int; if grow {more=make([]int,1)}", true},
		{"var more []int; for grow {more=[]int{2}; break}", true},
		{"var more []int; f:=func(){more=[]int{2}}; if grow {f()}", true},
		{"var more []int; if grow {more,_=[]int{2},0}", true},
		{"more:=[]int{2}; if grow {more=nil}", true},
		{"more:=[]int{2}", false},
		{"var more=[]int{2}", false},
		{"type alias=[]int; var more=alias{2}", false},
		{"more:=make([]int,1)", false},
	} {
		for _, op := range []string{"append(x.a[:1:1],more...)", "slices.Insert(x.a[:1:1],0,more...)", "slices.AppendSeq(x.a[:1:1],slices.Values(more))"} {
			checkGuardSource(t, prefix+tt.init+"; s:="+op+"; clear(s); x.mu.Unlock()", tt.aliases)
		}
	}
}
