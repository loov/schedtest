package schedtest

import (
	"debug/buildinfo"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/loov/schedtest/internal/gosource"
	"github.com/loov/schedtest/internal/ssac"
	"golang.org/x/tools/go/ssa"
)

const (
	caseDir     = "internal/ssac/testdata/caseinput"
	clockDir    = "internal/ssac/testdata/clock"
	dynamicDir  = "internal/ssac/testdata/dynamic"
	fixedDir    = "internal/ssac/testdata/fixed"
	indexDir    = "internal/ssac/testdata/indexmem"
	loopDir     = "internal/ssac/testdata/loops"
	mapsDir     = "internal/ssac/testdata/maps"
	modelDir    = "internal/modeltest"
	mutexDir    = "internal/ssac/testdata/mutex"
	observerDir = "internal/ssac/testdata/laneobserver"
	progressDir = "internal/ssac/testdata/progress"
	rwmutexDir  = "internal/ssac/testdata/rwmutex"
	selectDir   = "internal/ssac/testdata/selectcase"
	sliceDir    = "internal/ssac/testdata/slices"
	structDir   = "internal/ssac/testdata/structcase"
	trylockDir  = "internal/ssac/testdata/trylock"
	variantsDir = "internal/ssac/testdata/variants"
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

// A fixture binary also contains ordinary tests from the package under
// study. Select the same entry point every time. The positional argument
// is an exact key, never a regular expression or a subtest filter.
func buildFixture(t *testing.T, tmp, dir string, code []byte, files map[string]string, checks string) string {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), "machine.go", code, parser.PackageClauseOnly)
	if err != nil {
		t.Fatal(err)
	}
	driver := fmt.Sprintf(`package %s

import (
 testingSSA "testing"
 fixturetestSSA "github.com/loov/schedtest/internal/fixturetest"
)

func TestSchedtestFixture(t *testingSSA.T) {
 fixturetestSSA.Run(t,map[string]func(*testingSSA.T){%s})
}
`, f.Name.Name, checks)
	addFixtureSource(t, dir, files, "driver", []byte(driver))
	return buildMachineIn(t, tmp, dir, code, files)
}

func addFixtureSource(t *testing.T, dir string, files map[string]string, name string, src []byte) {
	t.Helper()
	dest, err := filepath.Abs(filepath.Join(dir, name+"_fixture_test.go"))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := files[dest]; ok {
		t.Fatalf("duplicate fixture file %s", dest)
	}
	if _, err := os.Lstat(dest); !os.IsNotExist(err) {
		t.Fatalf("would shadow %s", dest)
	}
	path := filepath.Join(t.TempDir(), name+".go")
	writeTestFile(t, path, src)
	files[dest] = path
}

func fixtureResult(t *testing.T, dir, bin, id string, leaves ...string) (string, string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "go", "tool", "test2json", bin, "-test.v=test2json", "-test.run=^TestSchedtestFixture$", id)
	name := "TestSchedtestFixture/" + id
	expected := []string{"TestSchedtestFixture", name}
	for _, leaf := range leaves {
		expected = append(expected, name+"/"+leaf)
	}
	return collectTestResult(cmd, dir, expected...)
}

func requireFixture(t *testing.T, dir, bin, setup, id string, leaves ...string) {
	t.Helper()
	if result, log := fixtureResult(t, dir, bin, id, leaves...); result != "pass" {
		t.Fatalf("%s %s [%s]: %s\n%s", dir, setup, id, result, log)
	}
}

func TestFixtureDispatch(t *testing.T) {
	bin := buildFixture(t, t.TempDir(), fixedDir, []byte("package fixed\ntype flag int\ntype fixturetest int\ntype testing int\n"), map[string]string{}, `
 "inline.1": func(t *testingSSA.T){},
 "removed":func(t *testingSSA.T){t.Run("compiled",func(t *testingSSA.T){})},
 "inlineX1": func(t *testingSSA.T){t.Fatal("wrong sibling")},
 "frame":func(t *testingSSA.T){t.Skip("probe")},
 "partial":func(t *testingSSA.T){t.Run("child",func(t *testingSSA.T){t.Skip("probe")})},
 `)
	info, err := buildinfo.ReadFile(bin)
	if err != nil {
		t.Fatal(err)
	}
	var instrumented, cross bool
	for _, setting := range info.Settings {
		switch setting.Key {
		case "-race", "-asan", "-msan":
			instrumented = instrumented || setting.Value == "true"
		case "-tags":
			for _, tag := range strings.Fields(strings.ReplaceAll(setting.Value, ",", " ")) {
				cross = cross || tag == "crosscheck"
			}
		}
	}
	if instrumented != gosource.Instrumented() || cross != (crossCheck() != nil) {
		t.Fatalf("fixture build differs from parent: %v", info.Settings)
	}
	if got, log := fixtureResult(t, fixedDir, bin, "removed", "compiled", "compare"); got != "missing" {
		t.Fatalf("removed comparison: %s %s", got, log)
	}
	for _, tc := range []struct{ id, want string }{
		{"inline.1", "pass"}, {"inlineX1", "mismatch"}, {"frame", "skip"}, {"partial", "skip"}, {"compare", "mismatch"}, {"inline.*", "mismatch"},
	} {
		t.Run(tc.id, func(t *testing.T) {
			if got, log := fixtureResult(t, fixedDir, bin, tc.id); got != tc.want {
				t.Fatalf("got %s, want %s\n%s", got, tc.want, log)
			}
		})
	}
}

type machineCheck struct {
	kind, factory, params string
	compare               bool
}

// Checks for the same machine share its compilation. Give each check
// its own process so package variables start at their original values.
func runMachineChecks(t *testing.T, dir string, fn *ssa.Function, code []byte, checks ...machineCheck) {
	t.Helper()
	if len(checks) == 0 {
		t.Fatal("missing machine checks")
	}
	files := map[string]string{}
	var binding, entries strings.Builder
	var ids []string
	var compare, probes bool
	for _, c := range checks {
		compare = compare || c.compare
		probes = probes || c.kind == "Graph" || c.kind == "Lanes"
		fmt.Fprintf(&binding, "var check%sSSA=fixturetestSSA.%s[worldSSA]{Fixed:%s, Model:modelSSA, %s}\n", c.kind, c.kind, c.factory, c.params)
		add := func(method string) {
			id := c.kind + "." + method
			fmt.Fprintf(&entries, "%q:check%sSSA.%s,\n", id, c.kind, method)
			ids = append(ids, id)
		}
		add("Check")
		if c.compare {
			add("Compare")
		}
	}
	if compare {
		addManagedReference(t, dir, files, fn)
	}
	imports := `import fixturetestSSA "github.com/loov/schedtest/internal/fixturetest"`
	if probes {
		imports += `
import st "github.com/loov/schedtest"`
	}
	src := fmt.Sprintf("package %s\n%s\n%s", fn.Pkg.Pkg.Name(), imports, binding.String())
	addFixtureSource(t, dir, files, "binding", []byte(src))
	bin := buildFixture(t, t.TempDir(), dir, code, files, entries.String())
	for _, id := range ids {
		requireFixture(t, dir, bin, fn.String(), id)
	}
}

const (
	resultField     = "func(s %sworldSSA)int{return s.W0}"
	recoveredFields = "func(s %sworldSSA)(int,int32){return s.W0,s.W1}"
)

// Both layouts share one managed reference. The two processes isolate
// package variables and run only the subtest selected by the caller.
func runStructCase(t *testing.T, load func(*testing.T) *ssa.Package, setup, target, probe string) {
	t.Helper()
	var bin string
	parent := t
	for _, mode := range []string{"inline", "frame"} {
		t.Run(mode, func(t *testing.T) {
			if bin == "" {
				bin = buildStructCase(t, parent.TempDir(), structDir, load(t), setup, target, probe)
			}
			requireFixture(t, structDir, bin, setup, mode, "compiled", "compare")
		})
	}
}

func buildStructCase(t *testing.T, tmp, dir string, pkg *ssa.Package, setup, target, probe string) string {
	t.Helper()

	fn, helper := pkg.Func(setup), pkg.Func(target)
	if fn == nil || helper == nil {
		t.Fatalf("missing setup %s or helper %s", setup, target)
	}
	files := map[string]string{}
	addManagedReference(t, dir, files, fn)
	a, err := analyze(fn, ModelConfig{})
	if err != nil {
		t.Fatal(err)
	}
	var entries strings.Builder
	for _, layout := range []string{"inline", "frame"} {
		src, err := caseLayout(fn, &a, helper, layout == "frame")
		if err != nil {
			t.Fatalf("%s %s: %v", setup, layout, err)
		}
		addFixtureSource(t, dir, files, layout, src.Bind(layout))
		fmt.Fprintf(&entries, "%q:func(t *testingSSA.T){check%s(t,%smachineSSA,modelSSA", layout, setup, layout)
		if probe != "" {
			fmt.Fprintf(&entries, ","+probe, layout)
		}
		entries.WriteString(")},\n")
	}
	model := appendModelFactory(fn, []byte("package structcase\nimport st \"github.com/loov/schedtest\"\n"))
	return buildFixture(t, tmp, dir, model, files, entries.String())
}

func caseLayout(fn *ssa.Function, a *analysis, helper *ssa.Function, frame bool) (src ssac.Source, err error) {
	defer recoverFixed(fn, &err)
	cfg, err := fixedConfig(fn, a, nil)
	if err != nil {
		return nil, err
	}
	if frame {
		cfg.Frame = helper
	}
	found, wrong := false, false
	cfg.ObserveCall = func(target *ssa.Function, framed bool) {
		if target == helper {
			found = true
			wrong = wrong || framed != frame
		}
	}
	src, err = ssac.Fixed(fn, cfg)
	if err == nil && (!found || wrong) {
		return nil, fmt.Errorf("expected a call to %s with frame=%t", helper, frame)
	}
	return src, err
}

func TestFixtureAbsentHelper(t *testing.T) {
	pkg := loadTestPackage(t, structDir)
	fn := pkg.Func("DeferredDivide")
	a, err := analyze(fn, ModelConfig{})
	if err != nil {
		t.Fatal(err)
	}
	for _, frame := range []bool{false, true} {
		if _, err := caseLayout(fn, &a, pkg.Func("maybeFault"), frame); err == nil {
			t.Fatal("missing call accepted", frame)
		}
	}
}

// Files in _checks require a generated machine, so go test ./... never
// compiles them by itself. Each file has a unique ID, its relative path
// in the fixture. The driver tables contain those IDs as Go literals.
func TestFixtureInventory(t *testing.T) {
	t.Helper()
	referenced := map[string]bool{}
	drivers, err := filepath.Glob("compiled_*_test.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	for _, path := range drivers {
		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			lit, ok := n.(*ast.BasicLit)
			if ok && lit.Kind == token.STRING {
				id, err := strconv.Unquote(lit.Value)
				if err == nil && strings.HasPrefix(id, "_checks/") && strings.HasSuffix(id, ".go") {
					referenced[id] = true
				}
			}
			return true
		})
	}
	found := map[string]string{}
	for _, pattern := range []string{"examples/*", modelDir, "internal/ssac/testdata/*"} {
		files, err := filepath.Glob(filepath.Join(pattern, "_checks", "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		for _, path := range files {
			id := "_checks/" + filepath.Base(path)
			if prev := found[id]; prev != "" {
				t.Errorf("%s and %s share a fixture ID", path, prev)
			}
			found[id] = path
			if !referenced[id] {
				t.Errorf("%s has no driver", path)
			}
			if _, err := parser.ParseFile(fset, path, nil, 0); err != nil {
				t.Error(err)
			}
		}
	}
	for id := range referenced {
		if found[id] == "" {
			t.Errorf("missing fixture %s", id)
		}
	}
}
