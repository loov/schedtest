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

func TestAssignedElementViews(t *testing.T) {
	const prefix = transferImports + "type view struct{a []int}\n" + guardedSlice
	const insert = "[[]struct{a []int},struct{a []int}]"
	for _, tt := range []struct{ name, init string }{
		{"insert", "a:=slices.Insert" + insert + "(nil,0,view{x.a})"},
		{"replace", "f:=slices.Replace" + insert + ";a:=f(nil,0,0,view{x.a})"},
		{"append", "a:=append([]struct{a []int}{},view{x.a})"},
		{"stored", "a:=make([]struct{a []int},1);slices.Insert" + insert + "(a[:0],0,view{x.a})"},
		{"forced", "s:=make([]struct{a []int},1);a:=append(s[:0:0],view{x.a})"},
		{"spread", "a:=append([]struct{a []int}{},[]struct{a []int}{{x.a}}...)"},
		{"copy", "a:=make([]struct{a []int},1);copy(a,[]struct{a []int}{{x.a}})"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			src := prefix + tt.init + ";"
			checkGuardSource(t, src+"clear(a[0].a);x.mu.Unlock()", true)
			checkGuardSource(t, src+"a[0].a=nil;x.mu.Unlock()", false)
		})
	}
}

func TestAssertedFieldViews(t *testing.T) {
	const typ = "struct{a []int}"
	const val = typ + "{x.a}"
	for _, tt := range []struct{ name, pre, init string }{
		{"boxed", "", "y:=any(" + val + ").(" + typ + ")"},
		{"local", "", "var v any=" + val + ";y:=v.(" + typ + ")"},
		{"helper", "func boxIt(s []int) any{return " + typ + "{s}}\n", "y:=boxIt(x.a).(" + typ + ")"},
		{"closure", "", "y:=func()any{return " + val + "}().(" + typ + ")"},
		{"slice", "", "v:=[]any{" + val + "};y:=v[0].(" + typ + ")"},
		{"ok", "", "y,_:=any(" + val + ").(" + typ + ")"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			src := tt.pre + guardedSlice + tt.init + ";"
			checkGuard(t, src+"clear(y.a);x.mu.Unlock()", true)
			checkGuard(t, src+"y.a=nil;_=y;x.mu.Unlock()", false)
		})
	}
	checkGuard(t, guardedSlice+"switch y:=any("+val+").(type){case "+typ+":clear(y.a)};x.mu.Unlock()", true)
	checkGuard(t, guardedSlice+"_ = any("+val+");y:=any("+typ+"{}).("+typ+");clear(y.a);x.mu.Unlock()", false)
}
