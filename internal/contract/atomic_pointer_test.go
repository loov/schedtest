package contract

import (
	"strings"
	"testing"
)

// An atomic operation through a stored pointer writes what it leads to.
// A plain write of the same memory shows which shapes the check follows.
func TestAtomicPointers(t *testing.T) {
	const box = `package p
import("sync";"sync/atomic";"unsafe")
type count int64
type counter struct{p *int64}
func(c counter) add(){SET(c.p,1)}
func(c *counter) inc(){SET(c.p,1)}
type box struct{mu sync.Mutex;n int64;p,q *int64;in counter}
func plain(p *int64,_ int64){*p=1}
func add(p *int64){SET(p,1)}
func addAny[T ~int64](p *T){SET((*int64)(unsafe.Pointer(p)),1)}
func apply[T any](p *T,f func(*T)){f(p)}
func addType[P ~*int64](p P){SET((*int64)(p),1)}
func get[T any](v T)T{return v}
func(x *box) at()*int64{return x.p}
var _=atomic.LoadInt64
`
	for _, code := range []string{
		"SET(x.p,1)",
		"SET((x.p),1)",
		"SET((*int64)(x.p),1)",
		"SET((*int64)((*count)(x.p)),1)",
		"p:=x.p;SET(p,1)",
		"var p *int64;p=x.p;for range 2{SET(p,1)}",
		"p:=(*count)(x.p);SET((*int64)(p),1)",
		"pp:=&x.p;SET(*pp,1)",
		"set:=SET;set(x.p,1)",
		"add(x.p)",
		"addAny(x.p)",
		"addAny((*count)(x.p))",
		"addType(x.p)",
		"u:=unsafe.Pointer(x.p);SET((*int64)(u),1)",
		"apply(x.p,func(p *int64){SET(p,1)})",
		"apply(x.p,add)",
		"SET(get(x.p),1)",
		"SET(x.at(),1)",
		"func(){SET(x.p,1)}()",
		"defer func(p *int64){SET(p,1)}(x.p)",
		"defer SET(x.p,1)",
		"c:=counter{x.p};c.add()",
		"c:=&counter{x.p};c.inc()",
		"c:=counter{p:x.p};f:=c.add;f()",
		"s:=[]*int64{x.p};SET(s[0],1)",
		"for _,p:=range []*int64{x.p}{SET(p,1)}",
		"m:=map[int]*int64{0:x.p};SET(m[0],1)",
		"var i any=x.p;SET(i.(*int64),1)",
	} {
		run := func(set, cond string, want bool) {
			t.Run(set+" "+cond+" "+code, func(t *testing.T) {
				src := box + "//schedtest:ensures " + cond + "\nfunc(x *box) f(){x.mu.Lock();" + code + ";x.mu.Unlock()"
				if set == "atomic.LoadInt64" {
					src = strings.NewReplacer("SET;", set+";", "SET", set, ",1)", ")").Replace(src)
				}
				checkGuardSource(t, strings.ReplaceAll(src, "SET", set), want)
			})
		}
		address := strings.Contains(code, "&x.p") // counts as a write of x.p itself
		const read, load = "*x.p==1", "atomic.LoadInt64(x.p)==1"
		run("plain", read, true)
		run("plain", load, true)
		run("plain", "x.n==0&&x.q!=nil", false)
		for _, set := range []string{"atomic.AddInt64", "atomic.StoreInt64", "atomic.SwapInt64"} {
			run(set, read, true)
			run(set, "*x.p>old(*x.p)", true)
			run(set, "func(v int64)bool{return v>0}(*x.p)", true)
			run(set, load, address)
			run(set, "atomic.LoadInt64((*int64)((*count)(x.p)))==1", address)
			run(set, "x.p!=nil&&x.q!=nil&&x.n==0", address)
		}
		run("atomic.LoadInt64", read, address)
	}

	// These reach the memory through a type of sync/atomic, a slice or
	// another variable.
	const more = `package p
import("sync";"sync/atomic";"unsafe")
var _ unsafe.Pointer;var shared=new(int64);var pmu sync.Mutex
type box struct{mu sync.Mutex;p *int64;c *atomic.Int64;v atomic.Int64;ap atomic.Pointer[int64];pp **int64;s []int64;ps []*int64;u *unsafe.Pointer;g *gauge}
type gauge struct{n int64}
`
	for _, tt := range []struct {
		cond, code string
		want       bool
	}{
		{"x.c.Load()==1&&x.v.Load()==1", "x.c.Add(1);x.v.Add(1)", false},
		{"x.c!=nil", "x.c.Add(1)", false},
		{"x.p!=nil&&*x.p==1", "x.ap.Store(x.p);atomic.AddInt64(x.ap.Load(),1)", true},
		{"**x.pp==1", "atomic.AddInt64(*x.pp,1)", true},
		{"*x.ps[0]==1", "atomic.AddInt64(x.ps[0],1)", true},
		{"len(x.ps)==1&&x.pp!=nil", "atomic.AddInt64(x.ps[0],1);atomic.AddInt64(*x.pp,1)", false},
		{"atomic.LoadInt64(x.ps[0])==1", "atomic.AddInt64(x.ps[0],1)", false},
		{"atomic.LoadInt64(x.ps[0])==1", "x.ps[0]=nil", true},
		{"atomic.LoadInt64(x.p)==1", "atomic.AddInt64(x.p,1);x.p=nil", true},
		{"x.s[0]==1", "p:=&x.s[0];atomic.AddInt64(p,1)", true},
		{"x.s[0]==1", "atomic.AddInt64(&x.s[0],1)", true},
		{"x.g.n==1", "atomic.AddInt64(&x.g.n,1)", false}, // no lock next to n
		{"*x.u==nil", "atomic.StorePointer(x.u,nil)", true},
		{"atomic.LoadPointer(x.u)==nil", "atomic.StorePointer(x.u,nil)", false},
		{"*shared==1", "atomic.AddInt64(shared,1)", false}, // no package lock
		{"*shared==1", "atomic.AddInt64(shared,1);pmu.Unlock()", true},
		{"atomic.LoadInt64(shared)==1", "atomic.AddInt64(shared,1);pmu.Unlock()", false},
	} {
		t.Run(tt.cond+" "+tt.code, func(t *testing.T) {
			checkGuardSource(t, more+"//schedtest:ensures "+tt.cond+"\nfunc(x *box) f(){x.mu.Lock();"+tt.code+";x.mu.Unlock()", tt.want)
		})
	}
}

// A variable of type unsafe.Pointer leads to memory like any pointer.
func TestUnsafePointers(t *testing.T) {
	const box = "package p\nimport(\"sync\";\"unsafe\";\"foreign\")\nvar _=foreign.Count\ntype pair struct{a,b int64;s []int}\ntype box struct{mu sync.Mutex;p *int64;s []int;h *pair;u unsafe.Pointer}\nfunc at(u unsafe.Pointer)*int64{return (*int64)(u)}\n"
	for _, tt := range []struct {
		cond, code string
		want       bool
	}{
		{"*x.p==1", "u:=unsafe.Pointer(x.p);*(*int64)(u)=1", true},
		{"*x.p==1", "*at(unsafe.Pointer(x.p))=1", true},
		{"*x.p==1", "us:=[]unsafe.Pointer{unsafe.Pointer(x.p)};*(*int64)(us[0])=1", true},
		{"*x.p==1", "x.u=unsafe.Pointer(x.p);*(*int64)(x.u)=1", true},
		{"x.s[0]==1", "u:=unsafe.Pointer(&x.h.s);x.h.s=x.s;(*(*[]int)(u))[0]=1", true},
		{"*x.p==1", "foreign.Raw(unsafe.Pointer(x.p))", true},
		{"*x.p==1", "u:=unsafe.Pointer(x.p);_=*(*int64)(u)", false},
		{"x.p!=nil", "u:=unsafe.Pointer(x.p);_=u", false},
		{"x.s[0]==1", "u:=unsafe.Pointer(x.p);*(*int64)(u)=1", false},
	} {
		t.Run(tt.cond+" "+tt.code, func(t *testing.T) {
			checkGuardSource(t, box+"//schedtest:ensures "+tt.cond+"\nfunc(x *box) f(){x.mu.Lock();"+tt.code+";x.mu.Unlock()", tt.want)
		})
	}
}
