package contract

import "testing"

const atomicBox = "package p\nimport(\"sync\";\"sync/atomic\")\nvar _ atomic.Int64\ntype count int64\ntype box struct{mu sync.Mutex;n,m int64;c count;a [2]int64;s []int64;in struct{k int64};p *box}\n"

// The functions of sync/atomic synchronize like the methods of its types.
func TestAtomicFunctions(t *testing.T) {
	for _, field := range []string{"x.n", "(x.n)", "x.a[0]", "x.s[0]", "x.in.k"} {
		for _, use := range []string{
			"atomic.AddInt64(&" + field + ",1)",
			"atomic.StoreInt64((&" + field + "),1)",
			"atomic.CompareAndSwapInt64((*int64)(&" + field + "),0,1)",
			"func(){for range 2{atomic.AddInt64(&" + field + ",1)}}()",
		} {
			src := func(cond string) string {
				return atomicBox + "//schedtest:ensures " + cond + "\nfunc(x *box) f(){x.mu.Lock();x.mu.Unlock();" + use
			}
			load := "atomic.LoadInt64(&" + field + ")>0"
			checkGuardSource(t, src(load), false)
			checkGuardSource(t, src("atomic.LoadInt64((*int64)(&"+field+"))>0"), false)
			checkGuardSource(t, src("func()bool{return "+load+"}()"), false)
			checkGuardSource(t, src("x.m==0"), false)
			// A plain read depends on the other actors.
			checkGuardSource(t, src(field+">0"), true)
			checkGuardSource(t, src("func(v int64)bool{return v>0}("+field+")"), true)
			// So does an atomic one, once the lock guards a plain write.
			checkGuardSource(t, src(load)+";"+field+"++", true)
		}
	}
	const atEnd = "\nfunc(x *box) f(){x.mu.Lock();x.mu.Unlock();"
	const named = atomicBox + "//schedtest:ensures atomic.LoadInt64((*int64)(&x.c))>0" + atEnd
	checkGuardSource(t, named+"atomic.AddInt64((*int64)(&x.c),1)", false)
	checkGuardSource(t, named+"x.c++", true)
	// The address leads through a field that a lock guards.
	const hop = atomicBox + "//schedtest:ensures atomic.LoadInt64(&x.p.n)>0" + atEnd
	checkGuardSource(t, hop+"atomic.AddInt64(&x.p.n,1)", false)
	checkGuardSource(t, hop+"x.p=x", true)
	const index = atomicBox + "//schedtest:ensures atomic.LoadInt64(&x.a[x.m])>0" + atEnd
	checkGuardSource(t, index+"atomic.AddInt64(&x.a[0],1)", false)
	checkGuardSource(t, index+"x.m=1", true)
	// Elsewhere the address could serve for a plain write.
	const plain = atomicBox + "//schedtest:ensures atomic.LoadInt64(&x.n)>0" + atEnd
	for _, use := range []string{
		"p:=&x.n;*p=1",
		"add:=func(p *int64,_ int64)int64{(*p)++;return *p};add(&x.n,1)",
		"add:=atomic.AddInt64;add=func(p *int64,_ int64)int64{(*p)++;return *p};add(&x.n,1)",
		"atomic.AddInt64(func(p *int64)*int64{*p=1;return p}(&x.n),1)",
	} {
		checkGuardSource(t, plain+use, true)
	}
}
