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
