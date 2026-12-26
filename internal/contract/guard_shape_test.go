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
