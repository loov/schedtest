package contract

import (
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"go/types"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/loov/schedtest/internal/gosource"
	"golang.org/x/tools/go/types/typeutil"
)

// libraryCode finds the methods that the standard library calls on
// values of interface type. It keys functions by their full name, since
// each package is checked on its own.
type libraryCode struct {
	t        *testing.T
	packages map[string]map[string]*libraryFunc
}

type libraryFunc struct {
	recv    string              // the receiver's type name
	methods map[string][]string // interfaces by method called on them
	local   map[string]bool     // functions of the same package
	remote  map[string]string   // package of each function elsewhere that gets an interface
	results []string            // types of this package among the results
}

func (l *libraryCode) load(path string) map[string]*libraryFunc {
	if funcs, ok := l.packages[path]; ok {
		return funcs
	}
	funcs := map[string]*libraryFunc{}
	l.packages[path] = funcs
	if path == "unsafe" {
		return funcs
	}
	ctx := build.Default
	ctx.CgoEnabled = false
	bp, err := ctx.Import(path, ".", 0)
	if err != nil {
		l.t.Fatal(err)
	}
	fs := token.NewFileSet()
	var files []*ast.File
	for _, name := range bp.GoFiles {
		file, err := parser.ParseFile(fs, filepath.Join(bp.Dir, name), nil, parser.SkipObjectResolution)
		if err != nil {
			l.t.Fatal(err)
		}
		files = append(files, file)
	}
	info := &types.Info{Types: map[ast.Expr]types.TypeAndValue{}, Defs: map[*ast.Ident]types.Object{}, Uses: map[*ast.Ident]types.Object{}, Selections: map[*ast.SelectorExpr]*types.Selection{}, Instances: map[*ast.Ident]types.Instance{}}
	// The runtime uses compiler intrinsics that differ between the
	// importer and this check. An error there leaves the rest usable.
	cfg := types.Config{Importer: sources, FakeImportC: true, Error: func(error) {}}
	pkg, _ := cfg.Check(path, fs, files, info)
	for _, file := range files {
		for _, decl := range file.Decls {
			f := &libraryFunc{methods: map[string][]string{}, local: map[string]bool{}, remote: map[string]string{}}
			name := "var"
			if fn, ok := decl.(*ast.FuncDecl); ok {
				obj := info.Defs[fn.Name].(*types.Func)
				name = obj.FullName()
				if recv := obj.Signature().Recv(); recv != nil {
					if n := namedType(recv.Type()); n != nil {
						f.recv = n.Obj().Name()
					}
				}
				for v := range obj.Signature().Results().Variables() {
					if n := namedType(v.Type()); n != nil && n.Obj().Pkg() == pkg {
						f.results = append(f.results, n.Obj().Name())
					}
				}
			} else if old := funcs[name]; old != nil {
				f = old
			}
			funcs[name] = f
			ast.Inspect(decl, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.SelectorExpr:
					s := info.Selections[n]
					if s == nil || s.Kind() == types.FieldVal {
						break
					}
					fn := s.Obj().(*types.Func)
					recv := fn.Signature().Recv().Type()
					if types.IsInterface(recv) {
						if fn.Exported() {
							f.methods[fn.Name()] = append(f.methods[fn.Name()], types.TypeString(recv, nil))
						}
					} else if fn.Pkg() == pkg {
						f.local[fn.Origin().FullName()] = true
					}
				case *ast.Ident:
					if fn, ok := info.Uses[n].(*types.Func); ok && fn.Pkg() == pkg {
						f.local[fn.Origin().FullName()] = true
					}
				case *ast.CallExpr:
					fn := typeutil.StaticCallee(info, n)
					if fn == nil || fn.Pkg() == nil || fn.Pkg() == pkg {
						break
					}
					params := fn.Origin().Signature().Params()
					for i, arg := range n.Args {
						if params.Len() == 0 {
							break
						}
						p := params.At(min(i, params.Len()-1)).Type()
						if s, ok := p.Underlying().(*types.Slice); ok && fn.Signature().Variadic() {
							p = s.Elem()
						}
						if t := info.TypeOf(arg); t != nil && types.IsInterface(t) && types.IsInterface(p) {
							f.remote[fn.Origin().FullName()] = fn.Pkg().Path()
						}
					}
				}
				return true
			})
		}
	}
	return funcs
}

// calls returns the methods with the interfaces that declare them.
func (l *libraryCode) calls(path string) map[string][]string {
	out := map[string][]string{}
	seen := map[string]bool{}
	var visit func(path, name string)
	visit = func(path, name string) {
		if seen[path+" "+name] {
			return
		}
		seen[path+" "+name] = true
		funcs := l.load(path)
		f := funcs[name]
		if f == nil {
			return
		}
		for m, from := range f.methods {
			out[m] = append(out[m], from...)
		}
		for name := range f.local {
			visit(path, name)
		}
		for name, path := range f.remote {
			visit(path, name)
			// The result can keep the value, as with bufio.NewWriter.
			if made := l.load(path)[name]; made != nil {
				for other, f := range l.load(path) {
					if slices.Contains(made.results, f.recv) {
						visit(path, other)
					}
				}
			}
		}
	}
	for name := range l.load(path) {
		visit(path, name)
	}
	return out
}

// offered returns the methods of the interfaces that the exported functions
// and fields of a package take, whether or not it calls them.
func offered(pkg *types.Package) map[string][]string {
	out := map[string][]string{}
	add := func(t types.Type) {
		if s, ok := t.Underlying().(*types.Slice); ok {
			t = s.Elem()
		}
		if iface, ok := t.Underlying().(*types.Interface); ok {
			for m := range iface.Methods() {
				if m.Exported() {
					out[m.Name()] = append(out[m.Name()], types.TypeString(t, nil))
				}
			}
		}
	}
	take := func(fn *types.Func) {
		if fn.Exported() {
			for v := range fn.Signature().Params().Variables() {
				add(v.Type())
			}
		}
	}
	for _, name := range pkg.Scope().Names() {
		obj := pkg.Scope().Lookup(name)
		if fn, ok := obj.(*types.Func); ok {
			take(fn)
		}
		if typ, ok := obj.(*types.TypeName); ok && typ.Exported() {
			if n, ok := typ.Type().(*types.Named); ok {
				for m := range n.Methods() {
					take(m)
				}
			}
			if st, ok := typ.Type().Underlying().(*types.Struct); ok {
				for f := range st.Fields() {
					if f.Exported() {
						add(f.Type())
					}
				}
			}
		}
	}
	return out
}

// unlistedCalls explains the interfaces whose methods stay out of the
// calls of a library, for all packages or for one.
var unlistedCalls = map[string]string{
	"reflect.Type":               "an unexported method keeps other packages from implementing it",
	"internal/reflectlite.Type":  "the same",
	"internal/testlog.Interface": "only package testing sets the logger",
	"encoding/json/v2.coder":     "a constraint for the encoder and decoder of jsontext",
	"encoding/json/internal/jsonopts.experimentalFormatTagSupporter": "types of the standard library",
	"strings.replacer":       "the package chooses the algorithm",
	"testing.testDeps":       "the main function of a test supplies it",
	"testing.fuzzCrashError": "the fuzzing worker returns it",
	"context.canceler":       "an unexported method keeps other packages from implementing it",
	"interface{Network() internal/poll.String; PollFD() *internal/poll.FD}": "only package net can name the result types",
	"crypto/sha256 hash.Hash":     "a digest made by the package itself",
	"crypto/sha256 io.Writer":     "a digest made by the package itself",
	"crypto/sha512 hash.Hash":     "a digest made by the package itself",
	"crypto/sha512 io.Writer":     "a digest made by the package itself",
	"runtime error":               "only the message of a panic that ends the program",
	"runtime runtime.stringer":    "only the message of a panic that ends the program",
	"sync sync.Locker":            "Cond.Wait locks again before it returns",
	"testing context.Context":     "the context of a test",
	"testing context.afterFuncer": "the context of a test",
	"testing math/rand.Source":    "the package seeds its own source",
	"testing math/rand.Source64":  "the package seeds its own source",
}

// A method that is missing from the calls of a library could release a
// lock without notice.
func TestLibraryCalls(t *testing.T) {
	code := &libraryCode{t: t, packages: map[string]map[string]*libraryFunc{}}
	used := map[string]bool{}
	for _, path := range slices.Sorted(maps.Keys(libraries)) {
		if path == "" {
			continue
		}
		if gosource.IsRunner(path) {
			continue // the model checker works on interfaces of its own
		}
		pkg, err := sources.Import(path)
		if err != nil {
			t.Fatal(err)
		}
		known := strings.Fields(libraries[path].calls)
		for _, methods := range []map[string][]string{code.calls(path), offered(pkg)} {
			for name, from := range methods {
				if slices.Contains(known, name) {
					continue
				}
				for _, iface := range from {
					switch {
					case unlistedCalls[iface] != "":
						used[iface] = true
					case unlistedCalls[path+" "+iface] != "":
						used[path+" "+iface] = true
					default:
						t.Errorf("%s may call %s of %s", path, name, iface)
					}
				}
			}
		}
	}
	if _, err := sources.Import("encoding/json/jsontext"); err != nil {
		t.Skip("the exceptions are for Go 1.27 and later:", err)
	}
	for name := range unlistedCalls {
		if !used[name] {
			t.Errorf("no library needs the exception for %s", name)
		}
	}
	// The test finds methods behind a type assertion, a constructor and
	// another package.
	for path, names := range map[string]string{"encoding/json": "MarshalJSONTo AppendText", "bufio": "Write", "os": "Read", "context": "AfterFunc"} {
		calls := code.calls(path)
		for name := range strings.FieldsSeq(names) {
			if calls[name] == nil {
				t.Errorf("found no call of %s in %s", name, path)
			}
		}
	}
}

func TestLibraryCallbackMethods(t *testing.T) {
	const box = `package p
import("sync";"io";"io/fs";"os";"fmt";"context";"encoding";"encoding/binary";"encoding/json";JSONTEXT"log/slog";"path/filepath")
var _ io.Reader;var _ fs.FS;var _ os.File;var _ fmt.State;var _ context.Context;var _ encoding.TextAppender;var _=binary.Size;var _=json.Valid;var _ slog.Level;var _=filepath.Join
type box struct{mu sync.Mutex;n int}
type item struct{X *box}
`
	_, err := sources.Import("encoding/json/jsontext")
	imports := map[bool]string{false: "", true: "\"encoding/json/jsontext\";"}
	const none = "UNLOCK;return nil"
	for _, tt := range []struct{ pre, code string }{
		{"func(x *box) MarshalJSONTo(*jsontext.Encoder)error{" + none + "}", "json.Marshal(x)"},
		{"func(x *box) MarshalJSONTo(*jsontext.Encoder)error{" + none + "}", "json.Marshal([]any{x})"},
		{"func(x *box) MarshalJSONTo(*jsontext.Encoder)error{" + none + "}", "json.Marshal(item{x})"},
		{"func(x *box) MarshalJSONTo(*jsontext.Encoder)error{" + none + "}", "json.NewEncoder(io.Discard).Encode(x)"},
		{"func(x *box) MarshalJSONTo(*jsontext.Encoder)error{" + none + "}", "f:=json.Marshal;func(){f(x)}()"},
		{"func(x *box) UnmarshalJSONFrom(*jsontext.Decoder)error{" + none + "}", "json.Unmarshal(nil,x)"},
		{"func(x *box) UnmarshalJSONFrom(*jsontext.Decoder)error{" + none + "}", "json.Unmarshal(nil,&item{x})"},
		{"func(x *box) AppendText(b []byte)([]byte,error){UNLOCK;return b,nil}", "json.Marshal(x)"},
		{"func(x *box) AppendText(b []byte)([]byte,error){UNLOCK;return b,nil}", "json.Marshal(map[string]*box{\"\":x})"},
		{"func(x *box) MarshalJSONTo(*jsontext.Encoder)error{" + none + "}", "slog.New(slog.NewJSONHandler(io.Discard,nil)).Info(\"\",\"x\",x)"},
		{"func(x *box) Read(p []byte)(int,error){UNLOCK;return 0,io.EOF}", "os.Stdout.ReadFrom(x)"},
		{"func(x *box) Read(p []byte)(int,error){UNLOCK;return 0,io.EOF}", "var r io.Reader=x;defer os.Stdout.ReadFrom(r)"},
		{"func(x *box) Write(p []byte)(int,error){UNLOCK;return 0,io.EOF}", "os.Stdin.WriteTo(x)"},
		{"func(x *box) Open(string)(fs.File,error){UNLOCK;return nil,fs.ErrNotExist}", "os.CopyFS(\"\",x)"},
		{"type done struct{context.Context;x *box}\nfunc(d done) AfterFunc(func())func()bool{x:=d.x;" + none + "}", "context.WithCancel(done{context.Background(),x})"},
		{"type done struct{context.Context;x *box}\nfunc(d done) AfterFunc(func())func()bool{x:=d.x;" + none + "}", "var c context.Context=done{context.Background(),x};context.WithTimeout(c,1)"},
		{"func(x *box) Level()slog.Level{UNLOCK;return 0}", "slog.NewTextHandler(io.Discard,&slog.HandlerOptions{Level:x}).Enabled(nil,0)"},
		{"func(x *box) Level()slog.Level{UNLOCK;return 0}", "o:=&slog.HandlerOptions{};o.Level=x;h:=slog.NewTextHandler(io.Discard,o);slog.New(h).Info(\"\")"},
		{"type order struct{binary.ByteOrder;x *box}\nfunc(o order) Uint16([]byte)uint16{x:=o.x;UNLOCK;return 0}", "var v uint16;binary.Read(os.Stdin,order{binary.BigEndian,x},&v)"},
		{"type order struct{binary.ByteOrder;x *box}\nfunc(o order) PutUint16([]byte,uint16){x:=o.x;UNLOCK}", "binary.Write(io.Discard,order{binary.BigEndian,x},uint16(1))"},
		{"type state struct{fmt.State;x *box}\nfunc(s state) Width()(int,bool){x:=s.x;UNLOCK;return 0,false}", "fmt.FormatString(state{nil,x},'v')"},
	} {
		t.Run(tt.pre+" "+tt.code, func(t *testing.T) {
			text := strings.Contains(tt.pre, "jsontext.")
			if text && err != nil {
				t.Skip(err) // needs Go 1.27
			}
			src := strings.ReplaceAll(box, "JSONTEXT", imports[text]) + tt.pre + "\n//schedtest:ensures x.n>0\nfunc(x *box) f(){x.n++;" + tt.code
			checkGuardSource(t, strings.ReplaceAll(src, "UNLOCK", "x.mu.Unlock()"), true)
			checkGuardSource(t, strings.ReplaceAll(src, "UNLOCK", "_=x"), false)
		})
	}
}

func TestLibraryAddressableElements(t *testing.T) {
	const prefix = `package p
import("sync";"encoding/json")
type box struct{mu sync.Mutex;n int}
type Item struct{ L *sync.Mutex }
type alias = Item
type holder[T any] struct{ V T }
func (i *Item) MarshalJSON() ([]byte,error) { i.L.Unlock();return nil,nil }
func enc[T any](v T){json.Marshal(v)}
//schedtest:ensures x.n>0
func(x *box) f(){x.mu.Lock();x.n++;
`
	for _, arg := range []string{"[]Item{{&x.mu}}", "&[1]Item{{&x.mu}}", "[]holder[Item]{{Item{&x.mu}}}", "[][1]alias{{{&x.mu}}}", "map[int][]Item{1:{{&x.mu}}}"} {
		checkGuardSource(t, prefix+"for range 2{func(){enc("+arg+")}()}", true)
		checkGuardSource(t, strings.Replace(prefix, "i.L.Unlock()", "_=i.L", 1)+"enc("+arg+")", false)
	}
	for _, arg := range []string{"Item{&x.mu}", "[1]Item{{&x.mu}}", "map[int]Item{1:{&x.mu}}", "[]any{Item{&x.mu}}"} {
		checkGuardSource(t, prefix+"json.Marshal("+arg+")", false)
	}
}

func TestLibraryUnboundFields(t *testing.T) {
	const prefix = `package p
import("sync";"encoding/json")
type box struct{mu sync.Mutex;n int}
var global *box
type Item struct{}
type holder struct{ V Item }
func (Item) MarshalJSON() ([]byte,error) { global.mu.Unlock();return nil,nil }
//schedtest:ensures x.n>0
func(x *box) f(){x.mu.Lock();x.n++;global=x;
`
	decode := strings.Replace(prefix, "func (Item) MarshalJSON() ([]byte,error) { global.mu.Unlock();return nil,nil }", "func (*Item) UnmarshalJSON([]byte) error { global.mu.Unlock();return nil }", 1)
	checkGuardSource(t, decode+`json.Unmarshal([]byte("{\"a\":{}}"),&map[string]Item{})`, true)
	for _, arg := range []string{"holder{}", "[]holder{{}}", "struct{ F holder }{}", "&holder{}"} {
		checkGuardSource(t, prefix+"json.Marshal("+arg+")", true)
		checkGuardSource(t, strings.Replace(prefix, "global.mu.Unlock()", "", 1)+"json.Marshal("+arg+")", false)
	}
}
