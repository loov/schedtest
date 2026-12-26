package contract

import "testing"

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
