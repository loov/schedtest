package schedtest

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"strconv"
	"testing"

	"golang.org/x/tools/go/ssa"
)

// Each group uses its own package. A filter that selects only a diagnostic
// in a small fixture should never load the modeltest corpus.
func fixturePackage(dir string) func(*testing.T) *ssa.Package {
	var pkg *ssa.Package
	return func(t *testing.T) *ssa.Package {
		t.Helper()
		if pkg == nil {
			pkg = loadTestPackage(t, dir)
		}
		return pkg
	}
}

// A setup can be the only scenario in the test, or a particular table
// entry. Never use the compiler's numbering of anonymous functions.
func fixtureSetup(t *testing.T, owner *ssa.Function, row string) *ssa.Function {
	t.Helper()
	if owner == nil {
		t.Fatalf("missing fixture owner for row %q", row)
	}
	var pos token.Pos
	if row != "" {
		var err error
		pos, err = fixtureRowPosition(owner.Syntax(), row)
		if err != nil {
			t.Fatalf("%s: %v", owner, err)
		}
	}
	var setups []*ssa.Function
	var visit func(*ssa.Function)
	visit = func(fn *ssa.Function) {
		for _, f := range fn.AnonFuncs {
			if len(f.Params) > 0 && scenarioPointer(f.Params[0].Type()) {
				if !pos.IsValid() || f.Pos() == pos {
					setups = append(setups, f)
				}
			} else {
				visit(f)
			}
		}
	}
	visit(owner)
	if len(setups) != 1 {
		t.Fatalf("%s row %q: found %d setups, want one", owner, row, len(setups))
	}
	return setups[0]
}

// Match string map keys and the name field of keyed or positional test
// rows. Only a direct setup literal belongs to that row.
func fixtureRowPosition(root ast.Node, row string) (token.Pos, error) {
	var positions []token.Pos
	matches := func(expr ast.Expr) bool {
		s, ok := expr.(*ast.BasicLit)
		if !ok || s.Kind != token.STRING {
			return false
		}
		v, err := strconv.Unquote(s.Value)
		return err == nil && v == row
	}
	var add func(ast.Expr)
	add = func(expr ast.Expr) {
		switch x := expr.(type) {
		case *ast.FuncLit:
			positions = append(positions, x.Pos())
		case *ast.CompositeLit:
			for _, elt := range x.Elts {
				if kv, ok := elt.(*ast.KeyValueExpr); ok {
					if id, ok := kv.Key.(*ast.Ident); ok && id.Name == "setup" {
						add(kv.Value)
					}
				} else if _, ok := elt.(*ast.FuncLit); ok {
					add(elt)
				}
			}
		}
	}
	if root != nil {
		ast.Inspect(root, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.KeyValueExpr:
				if matches(x.Key) {
					add(x.Value)
				}
			case *ast.CompositeLit:
				if len(x.Elts) > 0 && matches(x.Elts[0]) {
					add(x)
				}
				for _, elt := range x.Elts {
					if kv, ok := elt.(*ast.KeyValueExpr); ok {
						if id, ok := kv.Key.(*ast.Ident); ok && id.Name == "name" && matches(kv.Value) {
							add(x)
						}
					}
				}
			case *ast.FuncLit:
				return false
			}
			return true
		})
	}
	if len(positions) != 1 {
		return token.NoPos, fmt.Errorf("row %q has %d setup literals, want one", row, len(positions))
	}
	return positions[0], nil
}

func TestFixtureRows(t *testing.T) {
	for _, src := range []string{
		"map[string]F{\"other\": func(){}, \"target\": func(){}}",
		"[]row{{name:\"other\",setup:func(){}},{name:\"target\",setup:func(){}}}",
		"[]row{{\"other\",func(){}},{\"target\",func(){}}}",
	} {
		expr, err := parser.ParseExpr(src)
		if err != nil {
			t.Fatal(err)
		}
		var last token.Pos
		ast.Inspect(expr, func(n ast.Node) bool {
			if f, ok := n.(*ast.FuncLit); ok {
				last = f.Pos()
			}
			return true
		})
		if pos, err := fixtureRowPosition(expr, "target"); err != nil || pos != last {
			t.Fatalf("%s: %v, %v, want %v", src, pos, err, last)
		}
		if _, err := fixtureRowPosition(expr, "absent"); err == nil {
			t.Fatal("missing row accepted")
		}
		table := expr.(*ast.CompositeLit)
		table.Elts = append(table.Elts, table.Elts[1])
		if _, err := fixtureRowPosition(expr, "target"); err == nil {
			t.Fatal("duplicate row accepted")
		}
	}
}
