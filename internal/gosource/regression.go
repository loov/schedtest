package gosource

import (
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"io"
	"path"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// minReplaySteps matches schedtest's default MaxSteps, so a replay stops
// where the original search would have.
const minReplaySteps = 1000

// Regression describes a replay test for a named constructor, setup or spec.
type Regression struct {
	Package, Test, Target string
	Import, Body          string
	// Names lists other package-level names that Body uses.
	Names []string
}

// Write validates the test name and writes a formatted Go test that replays
// schedule. The step limit exceeds the schedule, since a replay that uses up
// the limit fails if more steps are possible.
func (r Regression) Write(w io.Writer, schedule string, steps int) error {
	if schedule == "" {
		return fmt.Errorf("missing regression schedule")
	}
	r.Body = fmt.Sprintf("opts:=schedtest.Options{Schedule:%q,MaxSteps:%d}\n%s", schedule, max(minReplaySteps, steps+1), r.Body)
	return r.WriteBody(w)
}

// WriteBody formats a complete regression body, including its replay options.
func (r Regression) WriteBody(w io.Writer) error {
	for _, name := range []string{r.Package, r.Test, r.Target} {
		if !token.IsIdentifier(name) || name == "_" {
			return fmt.Errorf("invalid Go identifier %q", name)
		}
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
 import("testing"; "github.com/loov/schedtest"%s)

 // %s replays the saved schedule for %s.
 func %s(t *testing.T){
 %s
 }`, r.Package, imports, r.Test, r.Target, r.Test, r.Body)))
	if err != nil {
		return err
	}
	for _, name := range append([]string{r.Target}, r.Names...) {
		if err := checkShadowed(src, name); err != nil {
			return err
		}
	}
	_, err = w.Write(src)
	return err
}

// checkShadowed rejects a package-level name that the generated file src
// imports or declares before every use. A use ahead of the declaration, as
// in m := run(m), still refers to the package.
func checkShadowed(src []byte, name string) error {
	file, err := parser.ParseFile(token.NewFileSet(), "", src, 0)
	if err != nil {
		return err
	}
	for _, x := range file.Imports {
		if p, _ := strconv.Unquote(x.Path.Value); path.Base(p) == name {
			return fmt.Errorf("the generated test imports a package called %s, rename the declaration %s", name, name)
		}
	}
	declared := false
	ast.Inspect(file, func(n ast.Node) bool {
		id, ok := n.(*ast.Ident)
		declared = declared || ok && id.Name == name && id.Obj != nil
		return true
	})
	if declared && !slices.ContainsFunc(file.Unresolved, func(id *ast.Ident) bool { return id.Name == name }) {
		return fmt.Errorf("the generated test declares its own %s, rename the declaration it hides", name)
	}
	return nil
}
