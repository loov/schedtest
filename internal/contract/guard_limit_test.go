package contract

import (
	"strings"
	"testing"
)

// The analysis can run out of work in any of its steps. No ensures may
// pass because of that.
func TestWorkLimitSteps(t *testing.T) {
	const head = "package p\nimport \"sync\"\ntype inner struct{k int;p *int}\ntype box struct{mu sync.Mutex;n int;in inner;s []int}\ntype outer struct{in *box;mu sync.Mutex}\nvar mu sync.Mutex;var rw sync.RWMutex;var n int;var app=struct{store *box}{new(box)}\nfunc release(l sync.Locker){l.Unlock()}\nfunc(x *box) unlock(){x.mu.Unlock()}\n"
	const promoted = "type node struct{};func(n *node) ok()bool{return n!=nil};type root struct{mu sync.Mutex;*node}\n"
	for _, tt := range []struct{ cond, body string }{
		{"func()bool{f:=(*root).ok;return f(z)}()", "z.mu.Lock();z.node=&node{};z.mu.Unlock()"},
		{"n>0", "mu.Lock();n++;mu.Unlock()"},
		{"n>0", "mu.Lock();n++;l:=&mu;l.Unlock()"},
		{"n>0", "rw.Lock();n++;release(&rw)"},
		{"n>0", "app.store.mu.Lock();n++;app.store.unlock()"},
		{"n>0", "s:=app.store;s.mu.Lock();n++;f:=s.mu.Unlock;func(){f()}()"},
		{"x.n>0", "x.mu.Lock();x.n++;x.mu.Unlock()"},
		{"x.n>0", "x.mu.Lock();p:=&x.n;*p=1;x.unlock()"},
		{"x.in.k>0", "x.mu.Lock();x.in=inner{};release(&x.mu)"},
		{"x.s[0]>0", "x.mu.Lock();s:=x.s;t:=[][]int{s};t[0][0]=1;f:=x.unlock;f()"},
		{"y.in.n>0", "y.mu.Lock();y.in.mu.Lock();y.in.n++;y.in.unlock();y.mu.Unlock()"},
		{"func()bool{return x.n>0&&n>0}()", "mu.Lock();n++;l:=&mu;l.Unlock()"},
	} {
		t.Run(tt.cond+" "+tt.body, func(t *testing.T) {
			src := head + promoted + "//schedtest:ensures " + tt.cond + "\nfunc f(x *box,y *outer,z *root){" + tt.body + "}\n"
			atLimit := 0
			for left := range 3000 {
				c := checked(t, "p", []string{"p.go"}, []string{src})
				c.work = maxWork - left
				_, err := c.Rewrite(c.files[0], []byte(src))
				if err == nil {
					t.Fatalf("accepted with %d steps left", left)
				}
				if !strings.Contains(err.Error(), "too many assignments") {
					if left == 0 {
						t.Fatal(err)
					}
					return // enough work for the whole analysis
				}
				atLimit++
			}
			t.Errorf("still at the limit after %d steps", atLimit)
		})
	}
}
