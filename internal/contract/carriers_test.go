package contract

import "testing"

func TestNestedFieldCopies(t *testing.T) {
	for _, tt := range []struct{ name, init, use string }{
		{"pointer", "var y *struct{a []int}=&struct{a []int}{x.a}", "y.a"},
		{"slice", "var y []struct{a []int}=[]struct{a []int}{{x.a}}", "y[0].a"},
		{"array", "var y [1]struct{a []int}=[1]struct{a []int}{{x.a}}", "y[0].a"},
		{"map", "var y map[int]struct{a []int}=map[int]struct{a []int}{1:{x.a}}", "y[1].a"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			src := guardedSlice + tt.init + ";s:=" + tt.use + ";"
			checkGuard(t, src+"clear(s);x.mu.Unlock()", true)
			checkGuard(t, src+"s=[]int{1};_=s;x.mu.Unlock()", false)
		})
	}
}

func TestCopiedMapKeys(t *testing.T) {
	const prefix = "type box struct{mu sync.Mutex;p *int}\n//schedtest:ensures *x.p==1\nfunc(x *box) f(){x.mu.Lock();"
	const m = "map[struct{p *int}]int"
	for _, init := range []string{
		"var y " + m + "=" + m + "{{x.p}:1};",
		"var v struct{m " + m + "}=struct{m " + m + "}{" + m + "{{x.p}:1}};y:=v.m;",
	} {
		src := prefix + init + "for k:=range y{"
		checkGuard(t, src+"*k.p=1};x.mu.Unlock()", true)
		checkGuard(t, src+"k.p=nil};x.mu.Unlock()", false)
	}
}
