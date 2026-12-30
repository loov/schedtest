package schedtest

import (
	"debug/buildinfo"
	"fmt"
	"go/ast"
	gobuild "go/build"
	"go/parser"
	"go/token"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/loov/schedtest/internal/compiler"
	"github.com/loov/schedtest/internal/fixturetest/fixtureargs"
	"github.com/loov/schedtest/internal/gosource"
	"golang.org/x/tools/go/ssa"
)

const (
	caseDir     = "internal/compilertest/caseinput"
	dynamicDir  = "internal/compilertest/dynamic"
	loopDir     = "internal/compilertest/loops"
	modelDir    = "internal/modeltest"
	mutexDir    = "internal/compilertest/mutex"
	sliceDir    = "internal/compilertest/slices"
	structDir   = "internal/compilertest/structcase"
	variantsDir = "internal/compilertest/variants"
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
	setups := fixtureSetups(owner, row)
	if len(setups) != 1 {
		t.Fatalf("%s row %q: found %d setups, want one", owner, row, len(setups))
	}
	return setups[0]
}

// Match SSA functions to the row by position. A positional row may
// contain unrelated callbacks as well as a setup.
func fixtureSetups(owner *ssa.Function, row string) []*ssa.Function {
	var positions []token.Pos
	if row != "" {
		positions = fixtureRowLiterals(owner.Syntax(), row)
	}
	var setups []*ssa.Function
	var visit func(*ssa.Function)
	visit = func(fn *ssa.Function) {
		for _, f := range fn.AnonFuncs {
			if len(f.Params) > 0 && scenarioPointer(f.Params[0].Type()) {
				if row == "" || slices.Contains(positions, f.Pos()) {
					setups = append(setups, f)
				}
			} else {
				visit(f)
			}
		}
	}
	visit(owner)
	return setups
}

// Match string map keys and the name field of keyed or positional test
// rows. Only a direct setup literal belongs to that row.
func fixtureRowLiterals(root ast.Node, row string) []token.Pos {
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
	return positions
}

func TestFixtureRows(t *testing.T) {
	pkg := loadTestPackage(t, "internal/compiler/testdata/dispatch")
	for _, name := range []string{"mapRows", "keyedRows", "positionalRows"} {
		t.Run(name, func(t *testing.T) {
			owner := pkg.Func(name)
			target := fixtureSetup(t, owner, "target")
			if target.Parent() != owner || len(target.Params) != 1 || !scenarioPointer(target.Params[0].Type()) {
				t.Fatalf("selected unrelated callback %s", target)
			}
			if got := fixtureSetups(owner, "absent"); len(got) != 0 {
				t.Fatalf("missing row matched %v", got)
			}
		})
	}
	if got := fixtureSetups(pkg.Func("keyedRows"), "repeated"); len(got) != 2 {
		t.Fatalf("expected ambiguity, got %v", got)
	}
}

// Keep the names we ask the child to run together with the Go expressions
// that implement them. Each child starts with fresh package variables.
type fixtureDriver struct {
	usesArgs bool
	machines []string
	ids      []string
	entries  []string
}

func (d *fixtureDriver) add(id, expr string) {
	d.ids = append(d.ids, id)
	d.entries = append(d.entries, fmt.Sprintf("%q: %s,", id, expr))
}

func (d *fixtureDriver) run(t *testing.T, dir string, code []byte, files map[string]string, ref *ssa.Function) {
	t.Helper()
	setup := t.Name()
	if ref != nil {
		addManagedReference(t, dir, files, ref)
		setup = ref.String()
	}
	f, err := parser.ParseFile(token.NewFileSet(), "machine.go", code, parser.PackageClauseOnly)
	if err != nil {
		t.Fatal(err)
	}
	addFixtureSource(t, dir, files, "layout", code)
	bin := d.build(t, dir, f.Name.Name, files)
	runChecks(t, dir, bin, setup, d.ids)
}

func runChecks(t *testing.T, dir, bin, setup string, ids []string) {
	t.Helper()
	for _, id := range ids {
		if result, log := fixtureResult(t, dir, bin, id); result != "pass" {
			t.Fatalf("%s %s [%s]: %s\n%s", dir, setup, id, result, log)
		}
	}
}

// A fixture binary also contains ordinary tests from the package under
// study. Select the same entry point every time. The positional argument
// is an exact key, never a regular expression or a subtest filter.
func (d *fixtureDriver) build(t *testing.T, dir, pkg string, files map[string]string) string {
	t.Helper()
	if len(d.ids) == 0 {
		t.Fatal("missing fixture checks")
	}
	var imports string
	if d.usesArgs {
		imports = `"github.com/loov/schedtest/internal/fixturetest/fixtureargs"`
	}
	driver := fmt.Sprintf(`package %s

import (
 testingSSA "testing"
 fixturetestSSA "github.com/loov/schedtest/internal/fixturetest"
 %s
)

func TestSchedtestFixture(t *testingSSA.T) {
 %s
 fixturetestSSA.Run(t,map[string]func(*testingSSA.T){%s})
}
`, pkg, imports, strings.Join(d.machines, "\n"), strings.Join(d.entries, "\n"))
	return buildMachineTest(t, dir, []byte(driver), files)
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

func TestFixtureDispatch(t *testing.T) {
	const dir = "internal/compiler/testdata/dispatch"
	// A fixture can depend on declarations provided by the caller's overlay.
	base := map[string]string{}
	addFixtureSource(t, dir, base, "caller", []byte("package dispatch\nconst fromCaller = 42\n"))
	setTestOverlay(t, base)

	d := fixtureDriver{}
	d.add("inline.1", `func(t *testingSSA.T){_ = fromCaller}`)
	d.add("removed", `func(t *testingSSA.T){t.Run("compiled",func(t *testingSSA.T){})}`)
	d.add("inlineX1", `func(t *testingSSA.T){t.Fatal("wrong sibling")}`)
	d.add("frame", `func(t *testingSSA.T){t.Skip("probe")}`)
	d.add("partial", `func(t *testingSSA.T){t.Run("child",func(t *testingSSA.T){t.Skip("probe")})}`)
	bin := d.build(t, dir, "dispatch", map[string]string{})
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
	if got, log := fixtureResult(t, dir, bin, "removed", "compiled", "compare"); got != "missing" {
		t.Fatalf("removed comparison: %s %s", got, log)
	}
	for _, tc := range []struct{ id, want string }{
		{"inline.1", "pass"}, {"inlineX1", "mismatch"}, {"frame", "skip"}, {"partial", "skip"}, {"compare", "mismatch"}, {"inline.*", "mismatch"},
	} {
		t.Run(tc.id, func(t *testing.T) {
			if got, log := fixtureResult(t, dir, bin, tc.id); got != tc.want {
				t.Fatalf("got %s, want %s\n%s", got, tc.want, log)
			}
		})
	}
}

type machineChecks struct {
	probe  *probeCall
	graph  *fixtureargs.Graph
	lanes  *fixtureargs.Lanes
	replay *fixtureargs.Replay

	skipLaneCompare bool // the reference uses a different lane partition
}

func graphCheck(states, steps, runs, all, extra int) *fixtureargs.Graph {
	return &fixtureargs.Graph{States: states, Steps: steps, Runs: runs, Paths: all, Extra: extra}
}

func (c machineChecks) needsFactory(fn *ssa.Function) bool {
	return c.probe == nil || c.probe.compare && len(fn.Params) == 1
}

// Emit only the checks used by this layout. Keep the arguments as data
// until the linker has chosen names for the generated factories.
func (d *fixtureDriver) bind(prefix string, fn *ssa.Function, checks machineChecks) ([]string, bool) {
	start := len(d.ids)
	var setup compiler.Source
	compare := false
	if checks.needsFactory(fn) {
		setup.Line("@m := fixturetestSSA.Machine[@worldSSA]{Fixed:@machineSSA, Model:@modelSSA}")
	}
	if p := checks.probe; p != nil {
		setup.Line("@probe := %s", p.call(fn))
		if p.compare {
			d.add(prefix+p.name+".Check", prefix+"probe.check")
			d.add(prefix+p.name+".Compare", prefix+"probe.compare")
			compare = true
		} else {
			d.add(prefix+p.name+".Check", prefix+"probe")
		}
	}
	d.machines = append(d.machines, string(setup.Bind(prefix)))
	add := func(name string, want any, withModel bool) {
		d.usesArgs = true
		call := fmt.Sprintf("%sm.%s(%#v)", prefix, name, want)
		d.add(prefix+name+".Check", call+".Check")
		if withModel {
			compare = true
			d.add(prefix+name+".Compare", call+".Compare")
		}
	}
	if c := checks.lanes; c != nil {
		add("Lanes", *c, !checks.skipLaneCompare)
	}
	if c := checks.graph; c != nil {
		add("Graph", *c, true)
	}
	if c := checks.replay; c != nil {
		add("Replay", *c, true)
	}
	return d.ids[start:], compare
}

// A mismatch in lane partitioning can exclude the managed lane check
// without excluding the managed graph comparison for the same machine.
func TestMachineCheckSelection(t *testing.T) {
	checks := machineChecks{lanes: &fixtureargs.Lanes{}, skipLaneCompare: true}
	var d fixtureDriver
	ids, compare := d.bind("left_", nil, checks)
	if compare || !slices.Equal(ids, []string{"left_Lanes.Check"}) {
		t.Fatalf("compiled only: %v, compare %v", d.ids, compare)
	}
	checks.graph = &fixtureargs.Graph{}
	ids, compare = d.bind("right_", nil, checks)
	if !compare || !slices.Equal(ids, []string{"right_Lanes.Check", "right_Graph.Check", "right_Graph.Compare"}) {
		t.Fatalf("with graph: %v, compare %v", d.ids, compare)
	}
}

func runMachineChecks(t *testing.T, dir string, fn *ssa.Function, code []byte, checks machineChecks) {
	t.Helper()
	var d fixtureDriver
	_, compare := d.bind("", fn, checks)
	if !compare {
		fn = nil
	}
	d.run(t, dir, code, map[string]string{}, fn)
}

func TestFixtureAbsentHelper(t *testing.T) {
	pkg := loadTestPackage(t, structDir)
	fn := pkg.Func("DeferredDivide")
	a, err := analyze(fn, ModelConfig{})
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := fixedConfig(fn, &a, nil)
	if err != nil {
		t.Fatal(err)
	}
	unused := pkg.Func("maybeFault")
	if unused == nil {
		t.Fatal("missing unrelated helper")
	}
	for _, frame := range []bool{false, true} {
		if _, err := compiler.FixedCall(fn, cfg, pkg.Func("divideResult"), frame); err != nil {
			t.Fatal(err)
		}
		if _, err := compiler.FixedCall(fn, cfg, unused, frame); err == nil {
			t.Fatalf("frame=%t: accepted unrelated helper %s", frame, unused)
		}
	}
}

// A missing embed fails at build time. Check the reverse direction too
// so a new standalone probe cannot be left out of the test binary.
func TestStandaloneProbes(t *testing.T) {
	pkg, err := gobuild.ImportDir(".", 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, root := range []string{"examples/*", modelDir, "internal/compilertest/*"} {
		files, err := filepath.Glob(filepath.Join(root, "_checks", "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		for _, file := range files {
			if !slices.Contains(pkg.TestEmbedPatterns, filepath.ToSlash(file)) {
				t.Errorf("%s has no test driver", file)
			}
		}
	}
}
