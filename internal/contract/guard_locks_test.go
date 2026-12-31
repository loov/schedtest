package contract

import "testing"

// A lock can sit in any part of the struct that is stored in place.
func TestLockShapes(t *testing.T) {
	const pre = "type inner struct{mu sync.Mutex;k int};type base struct{inner};type gen[T any] struct{l T};type tree []tree;type branch [1][]branch;type forest[T any] map[int][2]forest[T];type locks[T any] [][]T\n"
	for _, tt := range []struct {
		name, typ, lock string
		want            bool
	}{
		{"struct", "in inner", "x.in.mu", true},
		{"nested struct", "in struct{b base}", "x.in.b.mu", true},
		{"embedded struct", "base", "x.mu", true},
		{"rwmutex", "in struct{mu sync.RWMutex}", "x.in.mu", true},
		{"pointer lock", "in struct{mu *sync.Mutex}", "x.in.mu", true},
		{"locker", "in struct{mu sync.Locker}", "x.in.mu", true},
		{"generic", "in gen[sync.Mutex]", "x.in.l", true},
		{"array", "mus [2]sync.Mutex", "x.mus[0]", true},
		{"array of structs", "mus [2]inner", "x.mus[0].mu", true},
		{"nested array", "mus [2][1]sync.Mutex", "x.mus[0][0]", true},
		{"slice", "mus []sync.Mutex", "x.mus[0]", true},
		{"slice of pointers", "mus []*sync.Mutex", "x.mus[0]", true},
		{"slice of arrays", "mus [][1]sync.Mutex", "x.mus[0][0]", true},
		{"slice in struct", "in struct{mus []sync.Mutex}", "x.in.mus[0]", true},
		{"nested slices", "mus [][]sync.Mutex", "x.mus[0][0]", true},
		{"nested map", "mus map[int][]*sync.Mutex", "x.mus[0][0]", true},
		{"generic slices", "mus locks[sync.Mutex]", "x.mus[0][0]", true},
		{"map", "mus map[int]*sync.Mutex", "x.mus[0]", true},
		{"cond", "c *sync.Cond", "x.c.L", true},
		{"cond value", "c sync.Cond", "x.c.L", true},
		{"cond in struct", "in struct{c *sync.Cond}", "x.in.c.L", true},

		// These lead to another object, which its own lock guards.
		{"pointer to struct", "in *inner", "x.in.mu", false},
		{"slice of structs", "all []inner", "x.all[0].mu", false},
		{"slice of embedded locks", "all []struct{sync.Mutex}", "x.all[0]", false},
		{"map of structs", "all map[int]*inner", "x.all[0].mu", false},
		// Their own locks guard only their own state.
		{"once", "once sync.Once;l *inner", "x.l.mu", false},
		{"wait group", "wg sync.WaitGroup;sm sync.Map;p sync.Pool;l *inner", "x.l.mu", false},
		{"recursive array", "all branch;mu sync.Mutex", "x.mu", true},
		{"recursive map", "all forest[int];l *inner", "x.l.mu", false},
		{"nested objects", "all [][]inner", "x.all[0][0].mu", false},
		{"recursive", "all tree;l *inner", "x.l.mu", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			src := pre + "type box struct{" + tt.typ + ";n,m int}\n//schedtest:ensures x."
			end := "==1\nfunc(x *box) f(){" + tt.lock + ".Lock();x.n++;" + tt.lock + ".Unlock()"
			checkGuard(t, src+"n"+end, tt.want)
			checkGuard(t, src+"m"+end, false)
		})
	}
}

// An internal caller can bind an exported callback without telling us what
// another package will pass. The latter can pass the unlock method itself.
func TestExternalUnlockCallback(t *testing.T) {
	for _, tc := range []struct {
		name, body, call string
		want             bool
	}{
		{"Run", "f()", "", true},
		{"Run", "f()", "x.Run(func(){})", true},
		{"Run", "g:=f; defer g()", "x.Run(func(){})", true},
		{"Run", "func(){f()}()", "x.Run(func(){})", true},
		{"Run", "call(f)", "x.Run(func(){})", true},
		{"run", "f()", "x.run(func(){})", false},
		{"run", "f()", "x.run(x.Mu.Unlock)", true},
		{"Run", "_ = f", "x.Run(func(){})", false},
	} {
		src := `type Box struct{Mu sync.Mutex;n int}
func call[T ~func()](f T){f()}
func local(x *Box){` + tc.call + `}
//schedtest:ensures x.n>0
func(x *Box)` + tc.name + `(f func()){x.Mu.Lock();x.n++;` + tc.body
		t.Run(tc.name+tc.body, func(t *testing.T) { checkGuard(t, src, tc.want) })
	}
}

// A receiver hidden by the lock-state stub still reads the aggregate
// passed to lock. Inside old that copy happens before the unlock.
func TestOldLockReceiver(t *testing.T) {
	const prefix = `type box struct{mu *sync.Mutex; n int}
func lock(b box) *sync.Mutex { return b.mu }
//schedtest:ensures `
	for _, receiver := range []string{"lock(*x)", "lock(xs[0])"} {
		const fn = "\nfunc(x *box)test(xs []box){x.n++;x.mu.Unlock()"
		state := receiver + ".Locked()"
		checkGuard(t, prefix+state+fn, true)
		checkGuard(t, prefix+"old("+state+")"+fn, false)
		checkGuard(t, prefix+"old("+state+")=="+state+fn, true)
	}
}

// Returning an unexported function or method lets a caller supply
// x.Mu.Unlock even when all calls in this package pass a no-op.
func TestEscapingUnlockCallback(t *testing.T) {
	const box = "type Box struct{Mu sync.Mutex;n int}\n"
	const run = "//schedtest:ensures x.n>0\nfunc(x *Box)run(f func()){x.Mu.Lock();x.n++;f()"
	const local = "func local(x *Box){x.run(func(){})}\n"
	for _, tc := range []struct {
		name, source string
		want         bool
	}{
		{"method", "func Release(x *Box)func(func()){return x.run}", true},
		{"method expression", "var Run=(*Box).run", true},
		{"alias", "func Release(x *Box)func(func()){g:=x.run;return g}", true},
		{"closure", "func Release(x *Box)func(func()){g:=func(f func()){x.run(f)};g(func(){});return g}", true},
		{"generic", "func forward[T any](x *Box,f func()){x.run(f)};var Run=forward[int];func call(x *Box){forward[int](x,func(){})}", true},
		{"interface", "func Release(x interface{run(func())})func(func()){return x.run}", true},
		{"direct", "func Other(x *Box){(x.run)(func(){})}", false},
		{"local alias", "func Other(x *Box){g:=x.run;g(func(){})}", false},
		{"direct literal", "func Other(x *Box){func(f func()){x.run(f)}(func(){})}", false},
		{"generic direct", "func forward[T any](x *Box,f func()){x.run(f)};func Other(x *Box){forward[int](x,func(){})}", false},
	} {
		t.Run(tc.name, func(t *testing.T) { checkGuard(t, box+local+tc.source+"\n"+run, tc.want) })
	}
}

func TestExportedCallbackVariable(t *testing.T) {
	for _, tc := range []struct {
		decl, use string
		want      bool
	}{
		{"var Hook=func(){}", "Hook()", true},
		{"var Hook=func(){}", "h:=Hook;defer h()", true},
		{"var Hook=func(){}", "p:=&Hook;(*p)()", true},
		{"var Hook=func(){};func call[T ~func()](f T){f()}", "call(Hook)", true},
		{"var Hook=func(){}", "for range 2{func(){Hook()}()}", true},
		{"var hook=func(){}", "hook()", false},
		{"var Hook=func(){}", "Hook:=func(){};Hook()", false},
	} {
		src := tc.decl + `
type Box struct{Mu sync.Mutex;n int}
//schedtest:ensures x.n>0
func(x *Box)run(){x.Mu.Lock();x.n++;` + tc.use
		checkGuard(t, src, tc.want)
	}
}
