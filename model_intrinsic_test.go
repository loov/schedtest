package schedtest

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strconv"
	"strings"
	"testing"
)

// TestIntrinsicTable checks that the intrinsics table, which analysis uses
// to accept calls, matches the names Executor.call and clock execute.
func TestIntrinsicTable(t *testing.T) {
	handled := map[string]bool{}
	cases := map[string]bool{}
	fset := token.NewFileSet()
	for _, file := range []string{"model_call.go", "model_schedule.go", "model_assert.go"} {
		f, err := parser.ParseFile(fset, file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Name.Name != "call" && fn.Name.Name != "clock" && fn.Name.Name != "assertion" {
				continue
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.BasicLit:
					if s, err := strconv.Unquote(n.Value); err == nil {
						handled[s] = true
					}
				case *ast.SwitchStmt:
					if tag, ok := n.Tag.(*ast.Ident); !ok || tag.Name != "name" {
						return true
					}
					for _, stmt := range n.Body.List {
						for _, x := range stmt.(*ast.CaseClause).List {
							if lit, ok := x.(*ast.BasicLit); ok {
								s, _ := strconv.Unquote(lit.Value)
								cases[s] = true
							}
						}
					}
				}
				return true
			})
		}
	}
	for name := range intrinsics {
		if !handled[name] {
			t.Errorf("intrinsic %s is accepted at load but Executor.call does not handle it", name)
		}
	}
	for name := range cases {
		if _, ok := intrinsics[name]; !ok && strings.Contains(name, ".") {
			t.Errorf("Executor.call handles %s but intrinsic never returns it", name)
		}
	}
}
