package typeinfo

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"testing"

	"golang.org/x/tools/go/ssa"
)

// Both functions declare a recursive item. Only one uses its enclosing
// type parameter. A cache entry for the alias of one must not affect
// the other, regardless of which function the scan reaches first.
func TestRecursiveLocalAlias(t *testing.T) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "p.go", `package p
func generic[T any]() {
	type item struct { next *item; fn func() []T }
	type alias = item
}
func concrete[T any]() {
	type item struct { next *item; fn func() []int }
	type alias = item
}`, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	info := &types.Info{Defs: make(map[*ast.Ident]types.Object)}
	if _, err := new(types.Config).Check("p", fset, []*ast.File{file}, info); err != nil {
		t.Fatal(err)
	}
	var ptrs []types.Type
	for decl := range ast.Preorder(file) {
		if spec, ok := decl.(*ast.TypeSpec); ok && spec.Assign.IsValid() {
			ptrs = append(ptrs, types.NewPointer(info.Defs[spec.Name].Type()))
		}
	}
	generic, concrete := ptrs[0], ptrs[1]
	for _, first := range []types.Type{generic, concrete} {
		params := make(ParameterCache)
		for _, typ := range []types.Type{first, generic, concrete} {
			ret := &ssa.Return{Results: []ssa.Value{ssa.NewConst(nil, typ)}}
			got := params.Find(ret, ret.Operands(nil))
			if typ == generic && got != generic || typ == concrete && got != nil {
				t.Fatalf("first %v, operand %v, got %v", first, typ, got)
			}
		}
	}
}
