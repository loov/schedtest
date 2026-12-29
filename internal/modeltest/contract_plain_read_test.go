package modeltest

import (
	"strings"
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/modeltest/testdata/guarded"
)

// TestEnsuresPlainRead replaces each ensures by a plain read after the
// body. If that read can see what another actor did, the loader must have
// refused the ensures. Otherwise both programs pass.
func TestEnsuresPlainRead(t *testing.T) {
	plainReadPrograms(func(name, plainCode, markedCode string, refused bool) {
		t.Run(name, func(t *testing.T) {
			compile := func(code string) (schedtest.Machine[schedtest.ModelState], error) {
				cfg := schedtest.ModelConfig{Overlay: map[string][]byte{"testdata/guarded/guarded.go": []byte(code)}}
				return cfg.Compile(func(s *schedtest.Scenario) {
					x := guarded.New()
					s.Go("a", func(*schedtest.Actor) { x.Run(1) })
					s.Go("b", func(*schedtest.Actor) { x.Run(2) })
				})
			}
			plain, err := compile(plainCode)
			if err != nil {
				t.Fatal(err)
			}
			want := ""
			if refused {
				want = "changed"
			}
			checkReductions(t, plain, want)

			m, err := compile(markedCode)
			if refused {
				if err == nil || !strings.Contains(err.Error(), "a lock guards it") {
					t.Fatalf("want a refusal, got %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			checkReductions(t, m, "")
		})
	})
}
func plainReadPrograms(yield func(name, plain, marked string, refused bool)) {
	const header = `package guarded
import("bytes";"io";"sort";"sync";"sync/atomic")
var _ bytes.Buffer;var _ io.Reader;var _ sort.Interface;var _ atomic.Int32
type Box struct{mu sync.Mutex;n int;c int64;a,b []byte}
type writer struct{x *Box}
func(w writer) Write(p []byte)(int,error){w.x.mu.Unlock();return len(p),nil}
type order struct{x *Box}
func(o order) Len()int{o.x.mu.Unlock();return 0}
func(o order) Less(i,j int)bool{return false}
func(o order) Swap(i,j int){}
var mu sync.Mutex
var total int
var gap sync.Mutex
`
	for _, tt := range []struct {
		cond, body string
		refused    bool
	}{
		{"x.n==v", "x.mu.Lock();x.n=v;x.mu.Unlock()", true},
		{"x.n==v", "x.mu.Lock();x.n=v;io.WriteString(writer{x},\"\")", true},
		{"x.n==v", "x.mu.Lock();x.n=v;sort.Sort(order{x})", true},
		{"x.n==v", "x.mu.Lock();x.n=v;switch f:=any(x.mu.Unlock).(type){case func():f()}", true},
		{"x.a[0]==byte(v)", "x.mu.Lock();x.a[0]=byte(v);x.mu.Unlock()", true},
		{"x.a[0]==byte(v)", "x.mu.Lock();bytes.NewReader([]byte{byte(v)}).Read(x.a);x.mu.Unlock()", true},
		{"total==v", "mu.Lock();total=v;mu.Unlock()", true},

		{"len(x.a)==2", "x.mu.Lock();bytes.NewReader([]byte{byte(v)}).Read(x.a);x.mu.Unlock()", false},
		{"x.b[0]==7", "x.mu.Lock();bytes.NewReader([]byte{byte(v)}).Read(x.a);x.mu.Unlock()", false},
		{"x.b[0]==7", "x.mu.Lock();_=bytes.Equal(x.a,x.b);x.mu.Unlock()", false},
		{"atomic.LoadInt64(&x.c)>0", "x.mu.Lock();atomic.AddInt64(&x.c,1);x.mu.Unlock()", false},
	} {
		const box = "func New()*Box{return &Box{a:make([]byte,2),b:[]byte{7}}}\n"
		// The other lock lets actors switch between the unlock and the read.
		plain := header + box + "func(x *Box) Run(v int){" + tt.body + ";gap.Lock();gap.Unlock();if !(" + tt.cond + "){panic(\"changed\")}}\n"
		marked := header + box + "//schedtest:ensures " + tt.cond + "\nfunc(x *Box) Run(v int){" + tt.body + "}\n"
		yield(tt.cond+" "+tt.body, plain, marked, tt.refused)
	}
}
