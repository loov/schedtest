package schedtest

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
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
			// A name counts as handled only where the code dispatches on
			// it: a case label or a comparison with name. Other literals,
			// such as panic text, do not.
			literal := func(x ast.Expr) {
				if lit, ok := x.(*ast.BasicLit); ok && lit.Kind == token.STRING {
					s, _ := strconv.Unquote(lit.Value)
					handled[s] = true
				}
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.CaseClause:
					for _, x := range n.List {
						literal(x)
					}
				case *ast.BinaryExpr:
					if n.Op == token.EQL && (isIdent(n.X, "name") || isIdent(n.Y, "name")) {
						literal(n.X)
						literal(n.Y)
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

// TestIntrinsicMethods checks that a method of package strings does not
// pass for the function of the same name.
func TestIntrinsicMethods(t *testing.T) {
	m, err := Compile(func(s *Scenario) { s.Go("", func(a *Actor) { a.Step(strings.Replace("a", "a", "b", 1)) }) })
	if err != nil {
		t.Fatal(err)
	}
	for _, fn := range m.model.functions {
		pkg := fn.Prog.ImportedPackage("strings")
		if pkg == nil {
			t.Fatal("strings is not loaded")
		}
		method := fn.Prog.LookupMethod(types.NewPointer(pkg.Type("Replacer").Type()), pkg.Pkg, "Replace")
		if got := intrinsic(method); got != "" {
			t.Fatalf("(*strings.Replacer).Replace runs as %s", got)
		}
		if got := intrinsic(pkg.Func("Replace")); got != "strings.Replace" {
			t.Fatalf("strings.Replace runs as %q", got)
		}
		return
	}
}
