package contract

import (
	"strings"
	"testing"
)

func TestLauncherFields(t *testing.T) {
	const prefix = "type job struct{start func(func())}\n" + guardedSlice + "x.a[0]++;var wg sync.WaitGroup;"
	const call = "j.start(x.mu.Unlock);wg.Wait()"
	for _, init := range []string{
		"j:=struct{start func(func())}{wg.Go};",
		"j:=&job{wg.Go};",
		"a:=job{wg.Go};j:=a;",
		"j:=job{};j.start=wg.Go;",
		"j:=job{wg.Go};func(){j.start=wg.Go}();",
	} {
		checkGuard(t, prefix+init+call, false)
		checkGuard(t, prefix+init+"if x.a==nil{j.start=func(f func()){f()}};"+call, true)
	}
	const incoming = "type job struct{start func(func())}; func makeJob(w *sync.WaitGroup)job{return job{w.Go}};type box struct{mu sync.Mutex; a []int}\n//schedtest:ensures x.a[0]==1\nfunc(x *box) f(j job){x.mu.Lock();x.a[0]++;"
	checkGuard(t, incoming+"j.start(x.mu.Unlock)", true)
	checkGuard(t, prefix+"j:=job{wg.Go};f:=j.start;f(x.mu.Unlock);wg.Wait()", false)
	checkGuard(t, prefix+"j:=job{wg.Go};p:=&j.start;*p=func(f func()){f()};"+call, true)
	checkGuard(t, prefix+"j:=job{wg.Go};var k struct{start func(func())}=j;k.start=func(f func()){f()};j=k;"+call, true)
}

func TestPromotedMethodExpressionReads(t *testing.T) {
	const prefix = "type node struct{};func(n *node) ok()bool{return n!=nil};type box struct{mu sync.Mutex;*node}\n//schedtest:ensures func() bool {"
	const end = "}()\nfunc(x *box) f(){x.mu.Lock();x.node=&node{};x.mu.Unlock()"
	for _, tt := range []struct {
		body string
		want bool
	}{
		{"f:=(*box).ok;return f(x)", true},
		{"f:=(*box).ok;g:=f;return g(x)", true},
		{"f:=(*box).ok;return func()bool{return f(x)}()", true},
		{"f:=(*box).ok;return func(g func(*box)bool)bool{return g(x)}(f)", true},
		{"f:=(*box).ok;p:=&f;return (*p)(x)", true},
		{"f:=struct{fn func(*box)bool}{(*box).ok};return f.fn(x)", true},
		{"f:=(*box).ok;return f!=nil", false},
		{"f:=(*box).ok;_=f;g:=func(*box)bool{return true};return g(x)", false},
	} {
		checkGuard(t, prefix+tt.body+end, tt.want)
	}

	d := maxSelections + 1
	body := "f:=" + strings.Repeat("[]", d) + "func(*box)bool" + strings.Repeat("{", d) + "(*box).ok" + strings.Repeat("}", d) + ";return f" + strings.Repeat("[0]", d) + "(x)"
	_, err := rewrite(t, "", decls+prefix+body+end+"}\n")
	if err == nil || !strings.Contains(err.Error(), "too many nested selections") {
		t.Fatalf("deep method expression: %v", err)
	}
}

func TestLauncherParameter(t *testing.T) {
	const prefix = "type box struct{mu sync.Mutex; a []int};func local(x *box,w *sync.WaitGroup){x.Run(w.Go)}\n//schedtest:ensures x.a[0]==1\nfunc(x *box) Run(start func(func())){x.mu.Lock();x.a[0]++;"
	for _, call := range []string{"start(x.mu.Unlock)", "s:=start;s(x.mu.Unlock)", "func(){start(x.mu.Unlock)}()", "for range 2{start(x.mu.Unlock)}"} {
		checkGuard(t, prefix+call, true)
	}
	checkGuard(t, "var w sync.WaitGroup;var Start=w.Go\n"+guardedSlice+"x.a[0]++;Start(x.mu.Unlock)", true)
}
