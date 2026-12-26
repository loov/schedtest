package contract

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"strings"
	"testing"
)

func TestBodyFlow(t *testing.T) {
	const code = `func f(x any, c chan int) {
	//schedtest:snapshot v = 1
	for {
		switch x.(type) {
		case int:
			//schedtest:assert true
		default:
			return
		}
		select {
		case <-c:
			//schedtest:assert true
		default:
			//schedtest:assert true
		}
		switch {
		case c == nil:
			//schedtest:assert true
			fallthrough
		default:
			//schedtest:assert true
		}
		break
	}
	func() {
		//schedtest:assert true
	}()
	//schedtest:assert v > 0
`
	for _, tt := range []struct{ tail, want string }{
		{"}", ""},
		{"return\n//schedtest:assert true\n}", "after return never runs"},
		{"for { continue\n//schedtest:assert true\n}\n}", "after continue never runs"},
		{"func() { panic(1)\n//schedtest:assert true\n}()\n}", "assert never runs"},
		{"func() { (panic(1))\n//schedtest:assert true\n}()\n}", "assert never runs"},
		{"goto out; out: ((panic(1)))\n//schedtest:snapshot a = 1\n//schedtest:assert a>0\n}", "never runs"},
		{"panic := func(int){}; (panic(1))\n//schedtest:assert true\n}", ""},
		{"goto out\n//schedtest:assert true\nout:\n}", "after goto never runs"},
	} {
		_, err := rewrite(t, "", decls+code+tt.tail)
		if tt.want == "" && err != nil || tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)) {
			t.Errorf("%s: got %v, want %q", tt.tail, err, tt.want)
		}
	}
}

func BenchmarkBodyFlow(b *testing.B) {
	const stmt = "x++\n//schedtest:assert true\n"
	fs := token.NewFileSet()
	file, err := parser.ParseFile(fs, "p.go", "package p\nfunc f(x int){\n"+strings.Repeat(stmt, 100)+"}", parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		b.Fatal(err)
	}
	body := file.Decls[0].(*ast.FuncDecl).Body
	p := place{kind: "assert", body: body, lists: []*[]ast.Stmt{&body.List}}
	c := New(fs, nil, new(types.Info), []*ast.File{file})
	b.ReportAllocs()
	for b.Loop() {
		r := &fileContracts{Rewriter: c}
		for _, group := range file.Comments {
			if err := r.follow(&p, group.List[0]); err != nil {
				b.Fatal(err)
			}
		}
	}
}
