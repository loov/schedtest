package contract

import (
	"go/types"
	"strings"
	"testing"
)

const libraryImports = `package p
import("sync";"io";"bytes";"bufio";"fmt";"sort";"slices";"strings";"errors";"context";"net/http";"math/rand";"container/heap";"container/list";"encoding/binary";"encoding/json";"unicode/utf8";"sync/atomic";"log";"strconv";"hash/crc32";"os";"testing";"reflect";"time")
var _ io.Reader;var _ bytes.Buffer;var _ bufio.Reader;var _ fmt.Stringer;var _ sort.Interface;var _=slices.Sort[[]int];var _ strings.Builder;var _=errors.New;var _ context.Context;var _ http.Handler;var _ rand.Rand;var _ heap.Interface;var _ list.List;var _ binary.ByteOrder;var _ json.Decoder;var _=utf8.Valid;var _ atomic.Int32;var _ log.Logger;var _=strconv.Itoa;var _=crc32.NewIEEE;var _ os.File;var _ testing.T;var _=reflect.DeepEqual;var _ time.Time
`

// A name that no longer exists would silently leave a function out.
func TestLibraryNames(t *testing.T) {
	for path, lib := range libraries {
		if path == "" {
			continue
		}
		pkg, err := sources.Import(path)
		if err != nil {
			t.Error(err)
			continue
		}
		for name := range strings.FieldsSeq(lib.reads + " " + lib.writes + " " + lib.views + " " + lib.results + " " + lib.runs + " " + lib.installs) {
			base, method, ok := strings.Cut(name, ".")
			obj := pkg.Scope().Lookup(base)
			if ok && obj != nil {
				obj, _, _ = types.LookupFieldOrMethod(obj.Type(), true, pkg, method)
			}
			fn, ok := obj.(*types.Func)
			if !ok || !listed(fn, name) {
				t.Errorf("%s has no function %s", path, name)
				continue
			}
			// An iterator returns no view but passes one to its callback.
			if res := fn.Signature().Results(); listed(fn, lib.views) && res.Len() > 0 {
				if _, ok := res.At(0).Type().Underlying().(*types.Signature); ok {
					t.Errorf("%s.%s returns a function, which needs a collectionOp", path, name)
				}
			}
		}
	}
}

func TestSpawnerNames(t *testing.T) {
	for _, s := range spawners {
		pkg, err := sources.Import(s.path)
		if err != nil {
			t.Fatal(err)
		}
		name := s.name
		if s.recv != "" {
			name = s.recv + "." + name
		}
		base, method, ok := strings.Cut(name, ".")
		obj := pkg.Scope().Lookup(base)
		if ok && obj != nil {
			obj, _, _ = types.LookupFieldOrMethod(obj.Type(), true, pkg, method)
		}
		if fn, ok := obj.(*types.Func); !ok || !spawns(fn) {
			t.Errorf("%s has no function %s", s.path, name)
		}
	}
}

func TestLibraryWrites(t *testing.T) {
	const box = "type src struct{};func(src) Read(p []byte)(int,error){p[0]=1;return 1,nil};type holder struct{Buf []byte;buf []byte};type box struct{mu sync.Mutex;a,b []byte;s []int;rows [][]byte;m map[string]int;p *int;w io.Writer;buf *bytes.Buffer;v any;rng *rand.Rand;c *sync.Cond}\n"
	for _, tt := range []struct {
		cond, pre, code string
		want            bool
	}{
		{"x.a[0]==1", "", "io.ReadFull(r,x.a)", true},
		{"x.a[0]==1", "", "r.Read(x.a)", true},
		{"x.a[0]==1", "", "src{}.Read(x.a)", true},
		{"x.a[0]==1", "", "binary.BigEndian.PutUint32(x.a,1)", true},
		{"x.a[0]==1", "", "fill:=io.ReadFull;fill(r,x.a)", true},
		{"x.a[0]==1", "", "fill:=r.Read;p:=&fill;(*p)(x.a)", true},
		{"x.a[0]==1", "", "io.Reader.Read(r,x.a)", true},
		{"x.a[0]==1", "", "a:=x.a[1:];for range 2{r.Read(a)}", true},
		{"x.a[0]==1", "", "func(){defer r.Read(x.a)}()", true},
		{"x.a[0]==1", "", "go r.Read(x.a)", true},
		{"x.a[0]==1", "func read[T ~[]byte](r io.Reader,a T){r.Read(a)}\n", "read(r,x.a)", true},
		{"x.a[0]==1", "func read[R io.Reader](r R,a []byte){r.Read(a)}\n", "read(r,x.a)", true},
		{"x.a[0]==1", "type both struct{io.Reader}\n", "both{r}.Read(x.a)", true},
		{"x.a[0]==1", "type both struct{*bytes.Reader}\n", "both{}.Read(x.a)", true},
		{"x.a[0]==1", "", "(*bytes.Reader).Read(bytes.NewReader(nil),x.a)", true},
		{"x.a[0]==1", "", "json.NewDecoder(r).Decode(holder{Buf:x.a})", true},
		{"x.a[0]==1", "", "var h holder;h.Buf=x.a;json.NewDecoder(r).Decode(&h)", true},
		{"x.a[0]==1", "", "http.NewRequest(\"\",\"\",bytes.NewBuffer(x.a))", true},
		{"x.a[0]==1", "", "var v any=x.a;json.Unmarshal(nil,v)", true},
		{"x.a[0]==1", "", "bytes.TrimSpace(x.a)[0]=1", true},
		{"x.a[0]==1", "", "p:=bytes.Split(x.a,nil);p[0][0]=1", true},
		{"x.a[0]==1", "", "_=strconv.AppendInt(x.a[:0],1,10)", true},
		{"x.a[0]==1", "func each(f func([]byte),a []byte){f(a)}\n", "each(func([]byte){},x.a)", false},
		{"x.a[0]==1", "func Each(f func([]byte),a []byte){f(a)};func use(a []byte){Each(nil,a)}\n", "", false},
		{"x.a[0]==1", "func(x *box) Each(f func([]byte)){f(x.a)}\n", "", true},
		{"x.rows[0]==nil", "", "io.ReadFull(r,x.rows[0])", true},
		{"x.s[0]==1", "", "sort.Sort(sort.Reverse(sort.IntSlice(x.s)))", true},
		{"x.s[0]==1", "", "sort.Sort(sort.IntSlice(x.s))", true},
		{"x.s[0]==1", "", "var p atomic.Pointer[[]int];p.Store(&[]int{1});l:=list.New();l.PushBack(x.s);l.Front().Value.([]int)[0]=1", true},
		{"x.s[0]==1", "", "sync.OnceValue(func()[]int{return x.s})()[0]=1", true},
		{"x.s[0]==1", "", "get:=func()[]int{return x.s};sync.OnceValue(get)()[0]=1", true},
		{"x.s[0]==1", "", "_=sync.OnceValue(func()int{return x.s[0]})()", false},
		{"x.m[\"\"]==1", "", "json.Unmarshal(nil,x.m)", true},
		{"*x.p==1", "", "fmt.Sscan(\"1\",x.p)", true},
		{"x.buf.Len()==1", "", "x.buf.WriteByte(1)", true},
		{"x.buf.Len()==1", "", "fmt.Fprint(x.buf,1)", true},

		// Only the memory behind the reference changes.
		{"len(x.a)==1", "", "io.ReadFull(r,x.a)", false},
		{"cap(x.a[:1])>0&&x.a!=nil", "", "io.ReadFull(r,x.a)", true},
		{"x.a!=nil&&x.w!=nil&&x.buf!=nil&&x.rng!=nil", "", "io.ReadFull(r,x.a);x.w.Write(nil);x.buf.Reset();x.rng.Intn(3)", false},
		{"len(x.m)==1", "", "json.Unmarshal(nil,x.m)", true},
		{"x.w!=nil", "", "x.w=nil", true},
		{"x.c.Waiters()==0", "", "http.Handle(\"\",http.NotFoundHandler());json.NewEncoder(x.w).Encode(x.c)", false},

		// Reading and unrelated memory.
		{"x.b[0]==1", "", "io.ReadFull(r,x.a)", false},
		{"x.a[0]==1", "", "io.ReadFull(r,make([]byte,1))", false},
		{"x.a[0]==1", "", "io.ReadFull(r,slices.Clone(x.a))", false},
		{"x.a[0]==1", "", "x.w.Write(x.a);bytes.NewBuffer(nil).Write(x.a);bufio.NewWriter(x.w).Write(x.a)", false},
		{"x.a[0]==1", "", "_=bytes.Equal(x.a,x.b)&&bytes.Contains(x.a,x.b)&&utf8.Valid(x.a);_=crc32.ChecksumIEEE(x.a)", false},
		{"x.a[0]==1", "", "_=binary.BigEndian.Uint32(x.a)", false},
		{"x.a[0]==1", "", "_=bytes.TrimSpace(x.a)[0]", false},
		{"x.a[0]==1", "", "p:=bytes.Split(x.a,nil);p[0]=nil", false},
		{"x.a[0]==1", "", "io.ReadAll(bytes.NewReader(x.a))", false},
		{"x.a[0]==1", "", "_=string(x.a)+strings.ToUpper(string(x.a))+strconv.Itoa(len(x.a))", false},
		{"x.a[0]==1", "", "fmt.Println(x.a);fmt.Fprintf(x.w,\"%x\",x.a);_=fmt.Sprint(x);log.Print(x.a,x)", false},
		{"x.a[0]==1", "", "_=slices.Contains(x.a,1)&&slices.Equal(x.a,x.b)", false},
		{"x.a[0]==1", "", "_=json.Valid(x.a);_,_=json.Marshal(x)", false},
		{"x.a[0]==1", "", "n:=0;json.Unmarshal(x.b,&n);y:=&src{};json.Unmarshal(nil,y)", false},
		{"x.a[0]==1", "", "var h holder;h.buf=x.a;json.NewDecoder(r).Decode(&h)", false},
		{"x.a[0]==1", "", "l:=list.New();l.PushBack(x);var p sync.Pool;p.Put(x);_=context.WithValue(context.Background(),0,x)", false},
		{"x.s[0]==1", "", "_=sort.IntsAreSorted(x.s)&&sort.SearchInts(x.s,1)>0", false},
	} {
		t.Run(tt.cond+" "+tt.pre+tt.code, func(t *testing.T) {
			checkGuardSource(t, libraryImports+box+tt.pre+"//schedtest:ensures "+tt.cond+"\nfunc(x *box) f(r io.Reader){x.mu.Lock();"+tt.code+";x.mu.Unlock()", tt.want)
		})
	}
}
