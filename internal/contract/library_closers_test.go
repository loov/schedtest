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

// An io.Closer from elsewhere can do as much as any unknown interface.
func TestUnknownClosers(t *testing.T) {
	for _, tt := range []struct {
		pre, params, code string
		want              bool
	}{
		{"", "r io.Closer", "r.Close()", true},
		{"", "r io.ReadCloser", "r.Close()", true},
		{"", "r io.WriteCloser", "defer r.Close()", true},
		{"", "r io.ReadWriteCloser", "func(){r.Close()}()", true},
		{"", "r io.Closer", "f:=r.Close;f()", true},
		{"", "r io.Closer", "io.Closer.Close(r)", true},
		{"", "r io.Closer", "s:=r;p:=&s;(*p).Close()", true},
		{"", "r io.Closer", "_=sync.OnceValue(r.Close)()", true},
		{"", "r struct{io.Closer}", "r.Close()", true},
		{"", "r []io.Closer", "for _,c:=range r{c.Close()}", true},
		{"func use(r io.Closer){done(r)}\n", "r io.Closer", "done(r)", true},
		{"", "", "x.any.Close()", true},
		{"func shut[C io.Closer](c C){c.Close()}\n", "r io.Closer", "shut(r)", true},
		{"", "r any", "if c,ok:=r.(io.Closer);ok{c.Close()}", true},
		{"type my interface{io.Closer;Flush()}\n", "r my", "r.Close()", true},

		{"", "", "var m sync.Map;v,_:=m.Load(1);v.(io.Closer).Close()", true},
		{"", "r io.Closer", "x.own.Close();r.Close()", true},

		// The value is known, or comes from a known library.
		{"", "", "x.own.Close()", false},
		{"", "", "x.src.Close()", false},
		{"", "", "x.log.Close();x.file.Close()", false},
		{"", "", "var c io.Closer=quiet{};c.Close()", false},
		{"", "", "f,_:=os.Open(\"\");defer f.Close()", false},
		{"", "", "f,_:=os.Open(\"\");var c io.Closer=f;c.Close()", false},
		{"", "", "r,w:=io.Pipe();r.Close();w.Close()", false},
		{"", "", "c:=io.NopCloser(new(bytes.Buffer));c.Close()", false},
		// The other interfaces of the known packages stay trusted.
		{"", "err error", "_=err.Error();_=fmt.Sprint(err)", false},
		{"", "w io.Writer", "w.Write(nil);fmt.Fprintln(w,1);bufio.NewWriter(w).Flush()", false},
		{"", "r io.Reader", "r.Read(nil);io.ReadAll(r)", false},
		{"", "r io.ReadCloser", "r.Read(nil);io.ReadAll(r)", false},
		{"", "c context.Context", "<-c.Done();_=c.Err();_=c.Value(1)", false},
		{"", "s fmt.Stringer", "_=s.String()", false},
		{"", "s sort.Interface", "sort.Sort(s)", false},
		{"", "t testing.TB", "t.Helper();t.Log(1)", false},
	} {
		t.Run(tt.pre+tt.params+" "+tt.code, func(t *testing.T) {
			checkGuardSource(t, closerBox+tt.pre+"//schedtest:ensures x.n>0\nfunc(x *box) f("+tt.params+"){x.n++;"+tt.code, tt.want)
		})
	}
}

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
		{"r rel", "_=sync.OnceFunc(r.Release)", false},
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
