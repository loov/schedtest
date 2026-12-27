package compiler

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/loov/schedtest/internal/gosource"
)

// TestAssertedMethods reads the source of each package in asserts. Every
// method of an interface that the package finds with a type assertion, a type
// switch or reflection has to be in the table, and so do the methods that
// the functions it calls look for. The exceptions tell why an actor's value
// does not get there.
func TestAssertedMethods(t *testing.T) {
	type place struct{ path, name string }
	const module = "github.com/loov/schedtest"
	exceptions := map[place]string{}
	for _, e := range []struct{ path, names, why string }{
		{"context", "Error", "the package stored the error itself"},
		{"encoding/json", "Format String GoString Error", "prints types and names, not values"},
		{"encoding/json/v2", "Format String GoString Error", "prints types and names, not values"},
		{"fmt", "ReadFrom WriteTo WriteString", "io.ReadFull only reads"},
		{"runtime", "Error String", "prints the value of a panic"},
		{"testing", "CrashPath Unwrap Is As", "looks at errors of the fuzzer and of files"},
		{"testing", "AfterFunc", "derives contexts from its own"},
		{"testing", "ReadFrom WriteTo WriteString", "copies the output of an example"},
		{module, "Get Set", "asks a flag of the testing package"},
		{module, "IsBoolFlag", "RunTest reads a command-line flag before starting the child"},
		{module, "Invariant", "runs between the steps"},
		{module, "RuntimeError", "only asks whether a panic value has the method"},
		{module, "Unwrap Is As", "reads errors after the actors have stopped"},
		{module, "ReadFrom WriteTo WriteString", "reads source files"},
		{module, "Elem", "looks at types of the code under test"},
		{module + "/linear", "Unwrap Is As", "reads errors after the actors have stopped"},
		{module + "/protocol", "Unwrap Is As ReadFrom WriteTo WriteString", "reads and writes checkpoint files"},
	} {
		for name := range strings.FieldsSeq(e.names) {
			exceptions[place{e.path, name}] = e.why
		}
	}
	// Interfaces for the syntax and the types of the code under test.
	internal := []string{"golang.org/x/tools/go/ssa", "go/types"}

	fs := token.NewFileSet()
	files := map[string][]*ast.File{}
	var all []*ast.File
	paths := slices.Sorted(maps.Keys(asserts))
	if _, err := gosource.Resolve(".", "encoding/json/v2"); err == nil {
		paths = append(paths, "encoding/json/v2") // Go 1.26 leaves it out
	}
	for _, path := range paths {
		pkg, err := gosource.Resolve(".", path)
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range pkg.GoFiles {
			f, err := parser.ParseFile(fs, filepath.Join(pkg.Dir, name), nil, parser.SkipObjectResolution)
			if err != nil {
				t.Fatal(err)
			}
			files[path] = append(files[path], f)
			all = append(all, f)
		}
	}
	importer := gosource.Importer(".", fs, all)
	used := map[place]bool{}
	for _, path := range paths {
		known := asserts[path].methods
		if strings.HasPrefix(path, "encoding/json") {
			known = append([]assertion{{"IsZero", 0, 1}}, asserts["errors"].methods...)
			for _, groups := range jsonMethods {
				for _, m := range slices.Concat(groups[0], groups[1]) {
					known = append(known, assertion{m.name, m.params, m.results})
				}
			}
		}
		info := &types.Info{Types: map[ast.Expr]types.TypeAndValue{}, Uses: map[*ast.Ident]types.Object{}, Instances: map[*ast.Ident]types.Instance{}}
		if _, err := (&types.Config{Importer: importer}).Check(path, fs, files[path], info); err != nil {
			t.Fatal(err)
		}
		want := func(n ast.Node, m assertion, how string) {
			if slices.Contains(known, m) {
				return
			}
			if at := (place{path, m.name}); exceptions[at] != "" {
				used[at] = true
				return
			}
			t.Errorf("%s: %s looks for %s, which asserts does not have", fs.Position(n.Pos()), how, m.name)
		}
		asserted := func(n ast.Node, t types.Type) {
			t = types.Unalias(t)
			iface, ok := t.Underlying().(*types.Interface)
			if _, param := t.(*types.TypeParam); !ok || param {
				return
			}
			if named, ok := t.(*types.Named); ok && named.Obj().Pkg() != nil && slices.Contains(internal, named.Obj().Pkg().Path()) {
				return
			}
			for m := range iface.Methods() {
				if !m.Exported() {
					return // no other package can implement it
				}
			}
			for m := range iface.Methods() {
				want(n, assertion{m.Name(), m.Signature().Params().Len(), m.Signature().Results().Len()}, "the package")
			}
		}
		for _, f := range files[path] {
			for n := range ast.Preorder(f) {
				switch n := n.(type) {
				case *ast.TypeAssertExpr:
					if n.Type != nil {
						asserted(n, info.TypeOf(n.Type))
					}
				case *ast.TypeSwitchStmt:
					for _, clause := range n.Body.List {
						for _, x := range clause.(*ast.CaseClause).List {
							if info.Types[x].IsType() {
								asserted(x, info.TypeOf(x))
							}
						}
					}
				case *ast.Ident:
					fn, ok := info.Uses[n].(*types.Func)
					if !ok || fn.Pkg() == nil || fn.Pkg().Path() == path {
						continue
					}
					if fn.Pkg().Path() == "reflect" {
						for arg := range info.Instances[n].TypeArgs.Types() {
							asserted(n, arg)
						}
					}
					if !takesInterface(fn.Signature()) {
						continue
					}
					scans := strings.Contains(fn.Name(), "can")
					for _, m := range asserts[fn.Pkg().Path()].methods {
						if fn.Pkg().Path() == "fmt" && scans != slices.Contains([]string{"Scan", "ReadRune", "UnreadRune"}, m.name) {
							continue
						}
						want(n, m, fn.FullName())
					}
				}
			}
		}
	}
	for at := range exceptions {
		if !used[at] && slices.Contains(paths, at.path) {
			t.Errorf("%s does not look for %s any more", at.path, at.name)
		}
	}
}
