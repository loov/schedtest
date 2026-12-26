package contract

import (
	"strings"
	"testing"
)

func TestLibraryUnlocks(t *testing.T) {
	// The handler type stands for one of an unknown package: net/http has
	// no entry in libraries.
	const box = `type box struct{mu sync.Mutex;n int;lock sync.Locker;c *sync.Cond}
type open struct{Mu *sync.Mutex}
type shut struct{mu *sync.Mutex}
type plain struct{N int;P *int;S []string}
type inner struct{*box}
func(x *box) Len()int{UNLOCK;return 2}
func(x *box) Less(i,j int)bool{return false}
func(x *box) Swap(i,j int){}
func(x *box) Write(p []byte)(int,error){UNLOCK;return len(p),nil}
func(x *box) String()string{UNLOCK;return ""}
func(x *box) ServeHTTP(http.ResponseWriter,*http.Request){UNLOCK}
func(x *box) quiet(){UNLOCK}
type calm struct{x *box}
func(calm) Write(p []byte)(int,error){return 0,nil}
func(c calm) private(){c.x.mu.Unlock()}
`
	const method = "//schedtest:ensures x.n>0\nfunc(x *box) f(){x.n++;"
	// These depend on what the methods of box do.
	for _, code := range []string{
		`io.WriteString(x,"a")`,
		`fmt.Fprint(x,"a")`,
		`fmt.Println(x)`,
		`fmt.Println([]any{x})`,
		`fmt.Fprintln(os.Stdout,struct{X any}{x})`,
		`print:=fmt.Fprint;print(x,"a")`,
		`print:=fmt.Fprint;p:=&print;func(){(*p)(x,"a")}()`,
		`for range 2{defer io.WriteString(x,"a")}`,
		`sort.Sort(x)`,
		`sort.Stable(sort.Reverse(x))`,
		`_=sort.IsSorted(x)`,
		`bw:=bufio.NewWriter(x);bw.Flush()`,
		`w:=bufio.NewWriter(x);h:=struct{w *bufio.Writer}{w};h.w.Flush()`,
		`io.Copy(x,strings.NewReader("a"))`,
		`io.MultiWriter(io.Discard,x).Write(nil)`,
		`var w io.Writer=x;io.WriteString(w,"a")`,
		`func(w io.Writer){io.WriteString(w,"a")}(x)`,
		`l:=log.New(x,"",0);l.Print(1)`,
		`log.Print(x)`,
		`http.HandlerFunc(nil).ServeHTTP(nil,nil);http.Handle("",x)`,
		`p:=sync.Pool{New:func()any{UNLOCK;return 1}};p.Get()`,
		`p:=&sync.Pool{};p.New=func()any{UNLOCK;return 1};_=p.Get()`,
		`h:=struct{sync.Pool}{sync.Pool{New:func()any{UNLOCK;return 1}}};h.Get()`,
	} {
		t.Run(code, func(t *testing.T) {
			fill := func(unlock string) string {
				return libraryImports + strings.ReplaceAll(box+method+code, "UNLOCK", unlock)
			}
			checkGuardSource(t, fill("x.mu.Unlock()"), true)
			checkGuardSource(t, fill("x.n++"), false)
		})
	}
	// These hand over a lock itself, or something unknown.
	for _, tt := range []struct {
		pre, params, code string
		want              bool
	}{
		{"", "", `http.Handle("",http.HandlerFunc(func(http.ResponseWriter,*http.Request){x.mu.Unlock()}))`, true},
		{"", "h http.Handler", `h.ServeHTTP(nil,nil)`, true},
		{"", "h http.Handler", `http.Handler.ServeHTTP(h,nil,nil)`, true},
		{"", "h http.Handler", `f:=h.ServeHTTP;f(nil,nil)`, true},
		{"", "", `http.Error(struct{http.ResponseWriter;Mu *sync.Mutex}{nil,&x.mu},"",0)`, true},
		{"type rel interface{Release()}\n", "r rel", `r.Release()`, true},
		{"type rel interface{Release()}\n", "r struct{rel}", `r.Release()`, true},
		{"type rel interface{Release()};func use[T rel](r T){r.Release()}\nfunc drop(r rel){use(r)}\n", "r rel", `drop(r)`, true},
		{"type rel interface{Release()};type no struct{};func(no) Release(){}\n", "", `var r rel=no{};r.Release()`, false},
		{"type rel interface{Release()};type no struct{};func(no) Release(){}\n", "r rel", `r.Release()`, true},
		{"", "v any", `rand.New(nil).Int();json.NewEncoder(io.Discard).Encode(1);http.DetectContentType(nil)`, false},
		{"", "", `var v any=&x.mu;reflect.ValueOf(v)`, true},
		{"", "", `reflect.ValueOf(open{&x.mu})`, true},
		{"", "", `reflect.ValueOf(&open{&x.mu})`, true},
		{"", "", `reflect.ValueOf([]open{{&x.mu}})`, true},
		{"", "", `reflect.ValueOf(map[string]*sync.Mutex{"":&x.mu})`, true},
		{"", "", `reflect.ValueOf(&x.mu)`, true},
		{"", "", `reflect.ValueOf(x.lock)`, true},
		{"", "", `reflect.ValueOf(x.c)`, true},
		{"", "", `reflect.ValueOf(x.mu.Unlock)`, true},
		{"", "", `reflect.ValueOf([]func(){x.mu.Unlock})`, true},
		{"", "", `f:=reflect.ValueOf;func(){f(&x.mu)}()`, true},
		{"", "v any", `reflect.ValueOf(v)`, true},
		{"", "", `go reflect.ValueOf(&x.mu)`, false},
		// No code outside this package reaches the lock.
		{"", "", `reflect.ValueOf(shut{&x.mu})`, false},
		{"", "", `reflect.ValueOf(calm{x})`, false},
		{"", "y *plain", `reflect.ValueOf(y)`, false},
		{"", "y *plain", `reflect.ValueOf([]any{*y,&y.N,y.P,1,"a",[]int{1}})`, false},
		{"", "", `reflect.ValueOf([]any{os.Stdout,&bytes.Buffer{},time.Now()})`, false},
		{"", "t *testing.T", `reflect.ValueOf(t);t.Log(x.n);t.Fatal(x.n)`, false},
		// Known library functions.
		{"", "ctx context.Context", `<-ctx.Done();_=ctx.Err();_=ctx.Value(1);_=context.WithValue(ctx,1,1)`, false},
		{"", "err error", `_=err.Error();_=errors.Is(err,io.EOF);_=fmt.Errorf("a %w",err)`, false},
		{"", "w io.Writer", `w.Write(nil);fmt.Fprintln(w,x.n);io.WriteString(w,"a")`, true},
		{"", "s []string", `_=strings.Join(s,"")+strings.TrimSpace("a")+strconv.Itoa(len(s))+fmt.Sprintf("%d",x.n)`, false},
		{"", "", `var o sync.Once;o.Do(func(){});var a atomic.Int64;a.Add(1);var m sync.Map;m.Store(1,&x.mu)`, false},
		{"", "", `_=context.WithValue(context.Background(),1,&x.mu);l:=list.New();l.PushBack(&x.mu)`, false},
		{"", "", `x.c.Broadcast();x.c.Signal()`, false},
	} {
		t.Run(tt.pre+tt.params+" "+tt.code, func(t *testing.T) {
			src := libraryImports + strings.ReplaceAll(box, "UNLOCK", "x.mu.Unlock()")
			checkGuardSource(t, src+tt.pre+"//schedtest:ensures x.n>0\nfunc(x *box) f("+tt.params+"){x.n++;"+tt.code, tt.want)
		})
	}
}
