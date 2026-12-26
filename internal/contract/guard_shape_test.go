package contract

import "testing"

func TestDefinedMutexPointer(t *testing.T) {
	for _, typ := range []string{"*sync.Mutex", "= *sync.Mutex", "*sync.RWMutex"} {
		lock := "sync.Mutex"
		if typ == "*sync.RWMutex" {
			lock = "sync.RWMutex"
		}
		const body = "type box struct{mu P; n int}\n//schedtest:ensures x.n>0\nfunc(x *box) f(){"
		prefix := "type P " + typ + ";" + body + "m:=(*" + lock + ")(x.mu);m.Lock();"
		checkGuard(t, prefix+"x.n++;m.Unlock()", true)
		checkGuard(t, prefix+"m.Unlock()", false)
	}
}

func TestGenericGuardedIndex(t *testing.T) {
	for _, constraint := range []string{"~[]elem", "elements", "~[]elem | ~[1]elem"} {
		for _, field := range []string{"n", "sibling"} {
			prefix := "type elem struct{ n,sibling int }; type elements interface{~[]elem};func update[S " + constraint + "](s S){s[0]." + field + "++};type box struct{mu sync.Mutex;a []elem}\n"
			checkGuard(t, prefix+"//schedtest:ensures x.a[0].n==1\nfunc(x *box) f(){x.mu.Lock();update(x.a);x.mu.Unlock()", field == "n")
		}
	}
}

func TestGuardedAggregateRead(t *testing.T) {
	const prefix = "type box struct{mu *sync.Mutex; n, sibling int};func inspect(b box)bool{return b.n==0};func(b box) value()bool{return true};func(b *box) ptr()bool{return true}\n//schedtest:ensures "
	const end = "\nfunc(x *box) f(xs []box){x.mu.Lock();x.n++;x.mu.Unlock()"
	for _, expr := range []string{"*x == (box{mu:x.mu, n:1})", "inspect(*x)", "inspect(xs[0])", "func()bool{ b:=*x;return b.n==0 }()", "inspect(*(&xs[0]))", "x.value()", "(*x).value()", "(*box).value(x)", "xs[0].value()"} {
		checkGuard(t, prefix+expr+end, true)
	}
	for _, expr := range []string{"&(*x)==x", "(*x).sibling==0", "xs[0].sibling==0", "old(inspect(*x))", "x.mu!=nil", "&xs[0]==x", "x.ptr()", "xs[0].ptr()"} {
		checkGuard(t, prefix+expr+end, false)
	}
}
