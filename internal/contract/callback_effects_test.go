package contract

import "testing"

func TestStoredCallbacks(t *testing.T) {
	const prefix = transferImports + "func pass[T any](v T)T{return v}\n" + guardedSlice + "x.a[0]++;"
	for _, tt := range []struct {
		body    string
		unlocks bool
	}{
		{"fs:=[]func(){x.mu.Unlock};slices.Reverse(fs)", false},
		{"fs:=[]func(){x.mu.Unlock};slices.Reverse(fs);fs[0]()", true},
		{"for range slices.Values([]func(){x.mu.Unlock}){}", false},
		{"for f:=range slices.Values([]func(){x.mu.Unlock}){f()}", true},
		{"_=pass(x.mu.Unlock)", false},
		{"f:=pass[func()];_=f(x.mu.Unlock)", false},
		{"f:=pass[func()];f(x.mu.Unlock)()", true},
		{"reverse:=slices.Reverse[[]func()];reverse([]func(){x.mu.Unlock})", false},
		{"values:=slices.Values[[]func()];for range values([]func(){x.mu.Unlock}){}", false},
		{"pass(x.mu.Unlock)()", true},
		{"func(cb func()){_ = cb}(x.mu.Unlock)", false},
		{"func(cb func()){cb()}(x.mu.Unlock)", true},
		{"slices.SortFunc(x.a,func(a,b int)int{x.mu.Unlock();return 0})", true},
		{"slices.SortedFunc(slices.Values(x.a),func(a,b int)int{x.mu.Unlock();return 0})", true},
		{"slices.Collect(func(y func(int)bool){x.mu.Unlock()})", true},
	} {
		t.Run(tt.body, func(t *testing.T) { checkGuardSource(t, prefix+tt.body, tt.unlocks) })
	}
	const pass = "func pass(cb func())func(){return cb}\n"
	checkGuard(t, pass+"type box struct{mu sync.Mutex;n int}\n//schedtest:ensures x.n>0\nfunc(x *box) f()func(){x.mu.Lock();x.n++;return pass(x.mu.Unlock)", false)
}

func TestRecursiveResultCalls(t *testing.T) {
	const prefix = "type box struct{mu sync.Mutex;a []int}\n//schedtest:ensures x.a[0]==1\nfunc(x *box) f(get bool)func(){if get{return x.mu.Unlock};x.mu.Lock();x.a[0]++;"
	for _, body := range []string{"x.f(true)()", "f:=x.f;defer f(true)()", "u:=x.f(true);func(){u()}()"} {
		checkGuard(t, prefix+body+";return nil", true)
	}
	checkGuard(t, prefix+"return x.f(true)", false)
}
