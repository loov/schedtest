package contract

import "testing"

const closerBox = `package p
import("sync";"io";"os";"fmt";"context";"bytes";"strings";"bufio";"sort";"testing";"foreign")
var _ io.Reader;var _ os.File;var _ fmt.Stringer;var _ context.Context;var _ bytes.Buffer;var _ strings.Reader;var _ bufio.Reader;var _ sort.Interface;var _ testing.T;var _=foreign.Count
type rel interface{Release()}
type quiet struct{};func(quiet) Close()error{return nil}
type box struct{mu sync.Mutex;n int;o sync.Once;file *os.File;own io.Closer;src io.ReadCloser;any io.Closer;log quiet}
func newBox(c io.Closer)*box{x:=&box{any:c};x.own=quiet{};x.src=io.NopCloser(strings.NewReader(""));return x}
func done(c io.Closer){c.Close()}
`

// A library calls a method value that it gets like a direct call.
func TestMethodCallbacks(t *testing.T) {
	const pre = "func(x *box) Read([]byte)(int,error){return 0,nil}\n"
	for _, tt := range []struct {
		params, code string
		want         bool
	}{
		{"r rel", "r.Release()", true},
		{"r rel", "x.o.Do(r.Release)", true},
		{"r rel", "f:=r.Release;x.o.Do(f)", true},
		{"r rel", "do:=x.o.Do;do(r.Release)", true},
		{"r rel", "sync.OnceFunc(r.Release)()", true},
		{"r rel", "x.o.Do(func(){r.Release()})", true},
		{"", "x.o.Do(func(){foreign.Drop(&x.mu)})", true},
		{"", "sync.OnceFunc(foreign.Quiet)()", false},
		{"", "x.o.Do(foreign.Quiet)", false},
		{"", "_=sync.OnceValue(x.file.Close)()", false},
		{"", "_=sync.OnceValue(x.own.Close)()", false},
		{"", "go x.o.Do(func(){x.mu.Unlock()})", false},
		{"r rel", "x.n=len(\"a\");_=r.Release", false},
	} {
		t.Run(tt.params+" "+tt.code, func(t *testing.T) {
			checkGuardSource(t, closerBox+pre+"//schedtest:ensures x.n>0\nfunc(x *box) f("+tt.params+"){x.n++;"+tt.code, tt.want)
		})
	}
	// The receiver can change as well.
	const src = closerBox + "type buf struct{mu sync.Mutex;b *bytes.Buffer;o sync.Once}\n//schedtest:ensures x.b.Len()==0\nfunc(x *buf) f(){x.mu.Lock();"
	checkGuardSource(t, src+"x.b.Reset();x.mu.Unlock()", true)
	checkGuardSource(t, src+"x.o.Do(x.b.Reset);x.mu.Unlock()", true)
	checkGuardSource(t, src+"f:=x.b.Reset;x.o.Do(f);x.mu.Unlock()", true)
	checkGuardSource(t, src+"x.o.Do(func(){});x.mu.Unlock()", false)
}
