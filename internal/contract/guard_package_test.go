package contract

import "testing"

func TestPackageVariables(t *testing.T) {
	const decls = `package p
import("sync";"sync/atomic";"flag";"slices";"fmt";"encoding/json")
var _ atomic.Int32;var _ flag.Flag;var _=slices.Sort[[]int];var _ fmt.Stringer;var _=json.Valid
type state struct{n,m int;p *int;in struct{k int}}
type box struct{mu sync.Mutex;n int}
type locked struct{sync.Mutex}
type act func()
func bump(p *int){*p++}
func release(l sync.Locker){l.Unlock()}
func(x *box) unlock(){x.mu.Unlock()}
`
	for _, tt := range []struct {
		vars, cond, body string
		want             bool
	}{
		{"mu sync.Mutex;n int", "n>0", "mu.Lock();n++;mu.Unlock()", true},
		{"mu sync.Mutex;n int", "n>0", "mu.Lock();n++;(*sync.Mutex).Unlock(&mu)", true},
		{"mu sync.Mutex;n int", "n>0", "defer (*sync.Mutex).Unlock(&mu);n++", true},
		{"mu sync.Mutex;n int", "n>0", "u:=(*sync.Mutex).Unlock;n++;u(&mu)", true},
		{"mu sync.Mutex;n int", "n>0", "u:=(*sync.Mutex).Unlock;p:=&mu;n++;func(){u(p)}()", true},
		{"mu sync.Mutex;n int", "n>0", "n++;sync.Locker.Unlock(&mu)", true},
		{"mu sync.RWMutex;n int", "n>0", "n++;(*sync.RWMutex).RUnlock(&mu)", true},
		{"mu sync.Mutex;n int", "n>0", "var local sync.Mutex;n++;(*sync.Mutex).Unlock(&local)", false},
		{"mu sync.Mutex;n int", "n>0", "var local sync.Mutex;u:=(*sync.Mutex).Unlock;n++;u(&local)", false},
		{"mu sync.Mutex;n int", "n>0", "mu.Lock();defer mu.Unlock();n=1", true},
		{"mu sync.RWMutex;n int", "n>0", "mu.Lock();bump(&n);mu.Unlock()", true},
		{"mu sync.RWMutex;n int", "(n)>0", "mu.RLock();mu.RUnlock();if x==nil{n=1}", true},
		{"mu=new(sync.Mutex);n int", "n>0", "n++;mu.Unlock()", true},
		{"mu sync.Locker=new(sync.Mutex);n int", "n>0", "n++;mu.Unlock()", true},
		{"mu [2]sync.Mutex;n int", "n>0", "n++;mu[1].Unlock()", true},
		{"mu locked;n int", "n>0", "n++;mu.Unlock()", true},
		{"st struct{mu sync.Mutex};n int", "n>0", "n++;st.mu.Unlock()", true},
		{"st=new(box);n int", "n>0", "n++;st.unlock()", true},
		{"mu sync.Mutex;n int", "n>0", "n++;l:=&mu;l.Unlock()", true},
		{"mu sync.Mutex;n int", "n>0", "n++;release(&mu)", true},
		{"mu sync.Mutex;n int", "n>0", "n++;func(){mu.Unlock()}()", true},
		{"mu sync.Mutex;n int", "n>0", "n++;f:=mu.Unlock;f()", true},
		{"mu sync.Mutex;n int;hook func()", "n>0", "n++;hook()", true},
		{"mu sync.Mutex;s state", "s.n>0", "s.n++;mu.Unlock()", true},
		{"mu sync.Mutex;s state", "s.in.k>0", "s.in=struct{k int}{1};mu.Unlock()", true},
		{"mu sync.Mutex;s state", "s==state{}", "s.n++;mu.Unlock()", true},
		{"mu sync.Mutex;s []int", "s[0]>0", "s[0]++;mu.Unlock()", true},
		{"mu sync.Mutex;s []int", "s[0]>0", "t:=s;t[0]++;mu.Unlock()", true},
		{"mu sync.Mutex;s []int", "len(s)>0", "s=append(s,1);mu.Unlock()", true},
		{"mu sync.Mutex;s []int", "slices.Contains(s,1)", "slices.Sort(s);mu.Unlock()", true},
		{"mu sync.Mutex;m=map[int]int{}", "len(m)>0", "m[1]=1;mu.Unlock()", true},
		{"mu sync.Mutex;p=new(int)", "*p>0", "p=nil;mu.Unlock()", true},
		{"mu sync.Mutex;n int", "func()bool{return n>0}()", "n++;mu.Unlock()", true},
		{"mu sync.Mutex;n int", "n>old(n)", "n++;mu.Unlock()", true},

		{"mu sync.Mutex;n int", "n>0", "mu.Lock();mu.Unlock()", false},
		{"mu sync.Mutex;n int", "n>0", "n++", false},
		{"mu sync.Mutex;n int", "n>0", "mu.Lock();n++", false},
		{"mu sync.Mutex;n int", "old(n)==0", "n++;mu.Unlock()", false},
		{"n int", "n>0", "n++;x.mu.Unlock()", false},
		{"mu sync.Mutex;n int", "n>0", "n++;x.mu.Unlock()", false},
		{"mu sync.Mutex;n int", "n>0", "n++;var l sync.Mutex;l.Lock();l.Unlock()", false},
		{"mu sync.Mutex;current sync.Locker", "current!=nil", "mu.Lock();current=&mu;mu.Unlock()", true},
		{"mu sync.Mutex;current sync.Locker", "current!=nil", "mu.Lock();p:=&current;*p=&mu;mu.Unlock()", true},
		{"mu sync.Mutex;current sync.Locker", "old(current!=nil)", "current=&mu;mu.Unlock()", false},
		{"mu sync.Mutex;current sync.Locker", "current!=nil", "mu.Lock();mu.Unlock()", false},
		{"mu sync.Mutex;p *sync.Mutex", "p.Locked()", "p=&mu;mu.Unlock()", true},
		{"mu sync.Mutex;n int", "!mu.Locked()", "n++;mu.Unlock()", false},
		{"mu sync.Mutex;n int", "x!=nil", "n:=0;n++;mu.Unlock()", false},
		{"mu sync.Mutex;n int", "atomic.LoadInt64(&k)>0", "atomic.AddInt64(&k,1);mu.Unlock()", false},
		{"mu sync.Mutex;n int", "k>0", "atomic.AddInt64(&k,1);mu.Unlock()", true},
		{"mu sync.Mutex;c atomic.Int64", "c.Load()>0", "c.Add(1);mu.Unlock()", false},
		{"mu sync.Mutex;s state", "s.m==0", "s.n++;mu.Unlock()", false},
		{"mu sync.Mutex;s state", "s.p==nil", "s.n++;mu.Unlock()", false},
		{"mu sync.Mutex;n int", "n>0", "n++;release(&x.mu)", false},
		{"mu sync.Mutex;n int", "n>0", "n++;x.unlock()", false},
		{"mu sync.Mutex;b=[]byte{1}", "len(b)==1&&b!=nil", "_=json.Unmarshal(nil,b);mu.Unlock()", false},
		{"mu sync.Mutex;b=[]byte{1}", "b[0]==1", "_=json.Unmarshal(nil,&b);mu.Unlock()", true},
		{"mu sync.Mutex;n,limit int=0,1", "limit>0", "n++;mu.Unlock()", false},
		{"mu sync.Mutex;n int;set int", "set>0", "n++;mu.Unlock()", false},
	} {
		t.Run(tt.vars+" "+tt.cond+" "+tt.body, func(t *testing.T) {
			checkGuardSource(t, decls+"var("+tt.vars+";k int64;started int)\nfunc init(){started=1}\n//schedtest:ensures "+tt.cond+"\nfunc f(x *box){"+tt.body, tt.want)
		})
	}
	// Code in init runs before anything else, but a closure can run later.
	for init, want := range map[string]bool{
		"n=1;n++;for n=range 2{};s.n=1": false,
		"hook=func(){n=1}":              true,
		"p=&n":                          true,
	} {
		t.Run(init, func(t *testing.T) {
			checkGuardSource(t, decls+"var(mu sync.Mutex;n int;s state;hook func();p *int)\nfunc init(){"+init+"}\n//schedtest:ensures n>0&&s.n>0\nfunc f(){mu.Lock();mu.Unlock()", want)
		})
	}
}
