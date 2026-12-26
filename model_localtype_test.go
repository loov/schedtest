package schedtest

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"testing"

	"golang.org/x/tools/go/ssa"
)

func TestLocalTypeNumbers(t *testing.T) {
	fset := token.NewFileSet()
	var files []*ast.File
	for _, src := range []string{
		`package p
 type Top int
 func first() { type _ int; type alias = Top }`,
		`package p
 func second() { for { type item int; break } }`,
	} {
		file, err := parser.ParseFile(fset, "", src, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, file)
	}
	info := &types.Info{Defs: map[*ast.Ident]types.Object{}}
	pkg, err := new(types.Config).Check("example/p", fset, files, info)
	if err != nil {
		t.Fatal(err)
	}
	prog := ssa.NewProgram(fset, 0)
	src := prog.CreatePackage(pkg, files, info, true)
	numberLocalTypes(src, files)
	p := program{analysis: analysis{functions: []*ssa.Function{src.Func("second")}}}
	for id, obj := range info.Defs {
		if id.Name == "item" {
			if got := p.writeType(obj.Type(), true); got != "example/p.item·2" {
				t.Fatalf("got %q", got)
			}
			if got := p.runtimeTypeName(obj.Type()); got != "p.item" {
				t.Fatalf("got %q", got)
			}
			return
		}
	}
	t.Fatal("missing local type")
}
