package gosource

import (
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"path"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Bool returns an untyped boolean constant even in packages that
// redeclare true or false.
func Bool(v bool) string {
	if v {
		return "0==0"
	}
	return "0!=0"
}

// Regression describes a replay test for a named constructor, setup or spec.
type Regression struct {
	Package, Test, Target string
	// Runner defaults to the compiled API. Import is an optional additional dependency.
	Runner, Import, Body string
	// Names lists other package-level names that Body uses.
	Names []string
}

// WriteBody validates the names and writes a formatted Go test. Body declares
// its own replay options.
func (r Regression) WriteBody(w io.Writer) error {
	for _, name := range []string{r.Package, r.Test, r.Target} {
		if !token.IsIdentifier(name) || name == "_" {
			return fmt.Errorf("invalid Go identifier %q", name)
		}
	}
	// We have a package name but no destination path. Refuse ambiguous
	// targets before emitting a test that could import its own package.
	if r.Runner == "" {
		r.Runner = SchedtestPath
	}
	if r.Package == path.Base(r.Runner) || r.Import == "github.com/loov/schedtest/"+r.Package {
		return fmt.Errorf("cannot rule out a self-import in package %s, use an external test package", r.Package)
	}
	suffix, ok := strings.CutPrefix(r.Test, "Test")
	first, _ := utf8.DecodeRuneInString(suffix)
	if !ok || unicode.IsLower(first) {
		return fmt.Errorf("expected a Test name")
	}
	imports := ""
	if r.Import != "" {
		imports = fmt.Sprintf("; %q", r.Import)
	}
	src, err := format.Source([]byte(fmt.Sprintf(`package %s
 import("testing"; %q%s)

 // %s replays the saved schedule for %s.
 func %s(t *testing.T){
 %s
 }`, r.Package, r.Runner, imports, r.Test, r.Target, r.Test, r.Body)))
	if err != nil {
		return err
	}
	if err := checkShadowed(src, append([]string{r.Target}, r.Names...)); err != nil {
		return err
	}
	_, err = w.Write(src)
	return err
}

// checkShadowed rejects a package-level name that the generated file src
// imports or declares before every use. A use ahead of the declaration, as
// in m := run(m), still refers to the package.
func checkShadowed(src []byte, names []string) error {
	file, err := parser.ParseFile(token.NewFileSet(), "", src, 0)
	if err != nil {
		return err
	}
	imports := map[string]bool{}
	for _, x := range file.Imports {
		p, _ := strconv.Unquote(x.Path.Value)
		imports[path.Base(p)] = true
	}
	declared := map[string]bool{}
	ast.Inspect(file, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok && id.Obj != nil {
			declared[id.Name] = true
		}
		return true
	})
	for _, id := range file.Unresolved {
		delete(declared, id.Name)
	}
	for _, name := range names {
		if imports[name] {
			return fmt.Errorf("the generated test imports a package called %s, rename the declaration %s", name, name)
		}
		if declared[name] {
			return fmt.Errorf("the generated test declares its own %s, rename the declaration it hides", name)
		}
	}
	return nil
}

// CheckPredeclared checks that generated references to predeclared names
// still resolve to the universe scope when compiled in pkg.
func CheckPredeclared(fs *token.FileSet, pkg *types.Package, file *ast.File) error {
	for _, id := range file.Unresolved {
		if types.Universe.Lookup(id.Name) == nil {
			continue
		}
		if obj := pkg.Scope().Lookup(id.Name); obj != nil {
			return fmt.Errorf("%v: package-level %s shadows a predeclared identifier used by generated code", fs.Position(obj.Pos()), id.Name)
		}
	}
	return nil
}
