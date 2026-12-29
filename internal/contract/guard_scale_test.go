package contract

import (
	"fmt"
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Every order of k variables assigned to each other is a separate path.
// A search that walks them one by one never finishes at this size.
func TestDenseAliases(t *testing.T) {
	const k = 40
	pairs := func(format string) string {
		var b strings.Builder
		for i := range k {
			for j := range k {
				if i != j {
					fmt.Fprintf(&b, format, i, j)
				}
			}
		}
		return b.String()
	}
	each := func(format string) string {
		var b strings.Builder
		for i := range k {
			fmt.Fprintf(&b, format, i)
		}
		return b.String()
	}
	const release = ";x.mu.Unlock()"
	// Each function returns the result of every other one.
	var results strings.Builder
	for i := range k {
		fmt.Fprintf(&results, "func g%d(n int,s []int)[]int{", i)
		results.WriteString(each("if n==1{return g%d(n,s)};"))
		results.WriteString("return s}\n")
	}
	for _, tt := range []struct {
		name, pre, code string
		want            bool
	}{
		{"fields", "type node struct{v int" + each(";p%d []int") + "}\n", "d:=&node{};" + pairs("d.p%d=d.p%d;") + "d.p1=x.a;d.p0[0]++" + release, true},
		{"unrelated fields", "type node struct{v int" + each(";p%d []int") + "}\n", "d:=&node{};" + pairs("d.p%d=d.p%d;") + "d.p0[0]++" + release, false},
		{"value fields", "type node struct{v int" + each(";p%d []int") + "}\n", "var d node;" + pairs("d.p%d=d.p%d;") + "d.p1=x.a;e:=d;e.p0[0]++" + release, true},
		{"locals", "", each("var p%d []int;") + pairs("p%d=p%d;") + "p1=x.a;p0[0]++" + release, true},
		{"elements", "", "s:=make([][]int,40);" + pairs("s[%d]=s[%d];") + "s[1]=x.a;s[0][0]++" + release, true},
		{"callback fields", "type node struct{v int" + each(";p%d func()") + "}\n", "x.a[0]++;d:=&node{};" + pairs("d.p%d=d.p%d;") + "d.p1=x.mu.Unlock;d.p0()", true},
		{"results", results.String(), "g0(1,x.a)[0]++" + release, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			checkGuard(t, tt.pre+guardedSlice+tt.code, tt.want)
		})
	}
	// The function to call can come from such a function as well.
	var b strings.Builder
	b.WriteString("type getter func()getter\n")
	for i := range k {
		fmt.Fprintf(&b, "func h%d(n int)getter{", i)
		b.WriteString(each("if n==1{return h%d(n)()};"))
		b.WriteString("return nil}\n")
	}
	checkGuard(t, b.String()+guardedSlice+"h0(1);x.a[0]++"+release, true)
}

// s = s[0] makes the path to the first s longer on every pass.
func TestRecursiveSelection(t *testing.T) {
	const pre = "type tree []tree;type box struct{mu sync.Mutex;a tree}\n//schedtest:ensures x.a[0]==nil\nfunc(x *box) f(){x.mu.Lock();"
	_, err := rewrite(t, "", decls+pre+"s:=x.a;for len(s)>0{s=s[0]};s[0]=nil;x.mu.Unlock()}\n")
	if err == nil || !strings.Contains(err.Error(), "too many nested selections") {
		t.Fatalf("recursive write: %v", err)
	}
	checkGuard(t, pre+"s:=x.a;for len(s)>0{s=s[0]};_=s;x.mu.Unlock()", false)
}

// checked type-checks files as rewrite does, but keeps the Rewriter.
func checked(t *testing.T, path string, names, srcs []string) *Rewriter {
	t.Helper()
	fs := token.NewFileSet()
	var files []*ast.File
	for i, src := range srcs {
		file, err := parser.ParseFile(fs, names[i], src, parser.ParseComments|parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, file)
	}
	info := &types.Info{Types: map[ast.Expr]types.TypeAndValue{}, Uses: map[*ast.Ident]types.Object{}, Scopes: map[ast.Node]*types.Scope{}, Selections: map[*ast.SelectorExpr]*types.Selection{}, Instances: map[*ast.Ident]types.Instance{}}
	cfg := types.Config{Importer: sources, FakeImportC: true}
	pkg, err := cfg.Check(path, fs, files, info)
	if err != nil {
		t.Fatal(err)
	}
	return New(fs, pkg, info, files)
}

// At the limit the analysis knows nothing about writes and unlocks. It
// must refuse a field next to a lock and may accept the rest.
func TestWorkLimit(t *testing.T) {
	for _, tt := range []struct {
		cond string
		want bool
	}{
		{"x.n>0", true},
		{"func()bool{return x.n>0}()", true},
		{"true", false},
		{"old(x.n)>0", false},
		{"n>0", false},
		{"y.n>0", false},
	} {
		src := decls + "type box struct{mu sync.Mutex;n int};type plain struct{n int}\n//schedtest:ensures " + tt.cond + "\nfunc(x *box) f(n int,y *plain){x.n++}\n"
		c := checked(t, "p", []string{"p.go"}, []string{src})
		c.work = maxWork + 1
		_, err := c.Rewrite(c.files[0], []byte(src))
		if (err != nil) != tt.want || err != nil && !strings.Contains(err.Error(), "p.go:21:1: ensures reads x.n, and the package has too many assignments") {
			t.Errorf("%s: want an error %t, got %v", tt.cond, tt.want, err)
		}
	}
}

// Assignments through pointers connect most variables of these packages.
func TestLargePackages(t *testing.T) {
	for _, path := range []string{"math/big", "go/types"} {
		bp, err := build.Import(path, "", 0)
		if err != nil {
			t.Fatal(err)
		}
		var srcs []string
		for _, name := range bp.GoFiles {
			src, err := os.ReadFile(filepath.Join(bp.Dir, name))
			if err != nil {
				t.Fatal(err)
			}
			srcs = append(srcs, string(src))
		}
		srcs[0] += "\n//schedtest:ensures true\nfunc added() {}\n"
		c := checked(t, path, bp.GoFiles, srcs)
		if _, err := c.Rewrite(c.files[0], []byte(srcs[0])); err != nil {
			t.Error(path, err)
		}
		if c.work > 2*maxWork {
			t.Errorf("%s took %d steps after the limit of %d", path, c.work-maxWork, maxWork)
		}
	}
}
