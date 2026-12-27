package schedtest

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/loov/schedtest/internal/contract"
	"github.com/loov/schedtest/internal/gosource"
	"github.com/loov/schedtest/internal/ssac"
	"golang.org/x/tools/go/ssa"
)

// Fixed layouts cannot yet run implicit checks on a setup object.
// Use the model's own index, including directives on nested fields.
func studyFixed(fn *ssa.Function) ([]byte, error) {
	var a analysis
	return ssac.Fixed(fn, func(f *ssa.Function) bool { return intrinsicOf(f) != nil }, func(n *types.Named) bool {
		sc := a.programScopes(fn.Prog)
		if sc.invariants()[n] != nil {
			return false
		}
		order, err := sc.order()
		if err != nil {
			return false
		}
		name := contract.ClassName(n)
		for class := range order.by {
			if class.typ == name {
				return false
			}
		}
		for pair := range order.before {
			if pair[0].typ == name || pair[1].typ == name {
				return false
			}
		}
		return true
	})
}

func studyPackage(t *testing.T, dir string) *ssa.Package {
	t.Helper()
	meta, err := gosource.List(dir)
	if err != nil {
		t.Fatal(err)
	}
	files, err := meta.TestFiles(append(meta.GoFiles, meta.TestGoFiles...)[0])
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := loadPackage(meta, files)
	if err != nil {
		t.Fatal(err)
	}
	return pkg
}

func studyWrite(t *testing.T, name string, b []byte) {
	t.Helper()
	if err := os.WriteFile(name, b, 0600); err != nil {
		t.Fatal(err)
	}
}

func studyBuild(t *testing.T, dir string, src []byte, extra map[string]string) string {
	t.Helper()
	tmp := t.TempDir()
	dest, err := filepath.Abs(filepath.Join(dir, "study_ssa_test.go"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(dest); !os.IsNotExist(err) {
		t.Fatal("would shadow", dest)
	}
	path := filepath.Join(tmp, "study.go")
	studyWrite(t, path, src)
	if extra == nil {
		extra = map[string]string{}
	}
	extra[dest] = path
	runtime, err := filepath.Abs("study_runtime.go")
	if err != nil {
		t.Fatal(err)
	}
	support, err := filepath.Abs("internal/ssac/testdata/fixed/runtime.txt")
	if err != nil {
		t.Fatal(err)
	}
	extra[runtime] = support
	overlay := filepath.Join(tmp, "overlay.json")
	b, err := json.Marshal(map[string]any{"Replace": extra})
	if err != nil {
		t.Fatal(err)
	}
	studyWrite(t, overlay, b)
	bin := filepath.Join(tmp, "study.test")
	cmd := exec.CommandContext(t.Context(), "go", "test", "-c", "-overlay="+overlay, "-o", bin, ".")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s\n%s", err, out, src)
	}
	return bin
}

func studyRun(t *testing.T, dir, bin string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), bin, args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	return string(out)
}

// TestFixedSSA compiles a fresh source fixture without a plan file. The
// overlay removes the bodies of both earlier execution paths.
func TestFixedSSA(t *testing.T) {
	const dir = "internal/ssac/testdata/fixed"
	pkg := studyPackage(t, dir)
	fn := pkg.Func("PageHits")
	checkFixedGraph(t, dir, pkg.Func("Conditional"), 3, 4, 2, 2)
	checkFixedGraph(t, dir, pkg.Func("SelectCall"), 5, 7, 3, 3)
	if _, err := analyze(fn, ModelConfig{}); err != nil {
		t.Fatal(err)
	}
	code, err := studyFixed(fn)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := studyFixed(pkg.Func("Unsupported")); err == nil || !strings.Contains(err.Error(), "program.go:") {
		t.Fatalf("missing diagnostic: %v", err)
	}
	checkFixedStudy(t, dir, "check", code)
}

func TestFixedIndexedSSA(t *testing.T) {
	const dir = "examples/indexed"
	fn := studyPackage(t, dir).Func("Latency")
	if _, err := analyze(fn, ModelConfig{}); err != nil {
		t.Fatal(err)
	}
	code, err := studyFixed(fn)
	if err != nil {
		t.Fatal(err)
	}
	checkFixedStudy(t, dir, "indexed", code)
}

func fixedWithModel(t *testing.T, fn *ssa.Function) []byte {
	t.Helper()
	if _, err := analyze(fn, ModelConfig{}); err != nil {
		t.Fatal(err)
	}
	code, err := studyFixed(fn)
	if err != nil {
		t.Fatal(err)
	}
	if fn.Parent() == nil {
		code = fmt.Appendf(code, "\nfunc modelSSA(cfg st.ModelConfig)(st.Machine[st.ModelState],error){return cfg.Compile(%s)}\n", fn.Name())
	} else {
		pos := fn.Prog.Fset.Position(fn.Pos())
		code = fmt.Appendf(code, "\nfunc modelSSA(cfg st.ModelConfig)(st.Machine[st.ModelState],error){return st.StudyInline(cfg,%q,%d)}\n", pos.Filename, pos.Line)
	}
	return code
}

func checkFixedGraph(t *testing.T, dir string, fn *ssa.Function, states, steps, runs, all int) {
	t.Helper()
	checkFixedGraphMerges(t, dir, fn, states, steps, runs, all, 0)
}

// Some continuations no longer need a caller operand retained by the
// model. Still check every prefix leading into and out of each merge.
func checkFixedGraphMerges(t *testing.T, dir string, fn *ssa.Function, states, steps, runs, all, extra int) {
	t.Helper()
	code := fixedWithModel(t, fn)
	code = fmt.Appendf(code, "const statesSSA,stepsSSA,runsSSA,allSSA,extraSSA=%d,%d,%d,%d,%d\n", states, steps, runs, all, extra)
	body, err := os.ReadFile("internal/ssac/testdata/fixed/graph.txt")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "graph.go")
	studyWrite(t, path, append([]byte("package "+fn.Pkg.Pkg.Name()+"\n"), body...))
	// A group offers one name in the model. Its native replay
	// label includes the member index, as does the fixed machine.
	runFixedStudy(t, dir, path, code, true)
}

func compareFixedStudy(t *testing.T, dir, fixture string, code []byte) {
	t.Helper()
	runFixedStudy(t, dir, "internal/ssac/testdata/fixed/"+fixture+".txt", code, true)
}

func checkFixedStudy(t *testing.T, dir, fixture string, code []byte) {
	t.Helper()
	runFixedStudy(t, dir, "internal/ssac/testdata/fixed/"+fixture+".txt", code, false)
}

// Run the fixed search without access to the prior runners. For
// comparison tests, rebuild with the model available as a reference.
func runFixedStudy(t *testing.T, dir, path string, code []byte, compare bool) {
	t.Helper()
	tests, err := filepath.Abs(path)
	if err != nil {
		t.Fatal(err)
	}
	dest, err := filepath.Abs(dir + "/check_ssa_test.go")
	if err != nil {
		t.Fatal(err)
	}
	over := map[string]string{dest: tests}
	guardRunners(t, over)
	bin := studyBuild(t, dir, code, over)
	studyRun(t, dir, bin, "-test.run=^TestCompiled$")
	if compare {
		over = map[string]string{dest: tests}
		bin = studyBuild(t, dir, code, over)
		studyRun(t, dir, bin, "-test.run=^TestCompare$")
	}
}

// guardRunners replaces the actual entry points in the test build. Merely
// checking the symbol table is insufficient because Machine links model
// callbacks even when the experiment never invokes them.
func guardRunners(t *testing.T, over map[string]string) {
	guards, err := filepath.Abs("runner_guards.go")
	if err != nil {
		t.Fatal(err)
	}
	temp := filepath.Join(t.TempDir(), "guards.go")
	studyWrite(t, temp, []byte(`package schedtest
 type studyTrap int
 const (traprunFrames studyTrap=iota; trapstepSSA; traplookupPlan)
 func verifyTrap(want studyTrap,call func()){
  defer func(){if got:=recover();got!=want{panic("inactive runner guard")}}()
  call()
 }
 func init(){
  v:=new(Executor)
  verifyTrap(traprunFrames,func(){v.runFrames(0)})
  verifyTrap(trapstepSSA,func(){v.stepSSA(nil)})
  verifyTrap(traplookupPlan,func(){lookupPlan(nil)})
 }
 `))
	over[guards] = temp
	for name, want := range map[string][]string{"model_exec.go": {"runFrames", "stepSSA"}, "check.go": {"lookupPlan"}} {
		path, err := filepath.Abs(name)
		if err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		fs := token.NewFileSet()
		file, err := parser.ParseFile(fs, path, data, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range slices.Backward(file.Decls) {
			f, ok := decl.(*ast.FuncDecl)
			if !ok {
				continue
			}
			idx := slices.Index(want, f.Name.Name)
			if idx < 0 {
				continue
			}
			want = slices.Delete(want, idx, idx+1)
			start, end := fs.Position(f.Body.Lbrace).Offset+1, fs.Position(f.Body.Rbrace).Offset
			data = slices.Replace(data, start, end, []byte(fmt.Sprintf("panic(trap%s)", f.Name.Name))...)
		}
		if len(want) != 0 {
			t.Fatal("missing guards", want)
		}
		tmp := filepath.Join(t.TempDir(), name)
		studyWrite(t, tmp, data)
		over[path] = tmp
	}
}

func TestFixedSliceSSA(t *testing.T) {
	const dir = "internal/ssac/testdata/slices"
	// go test ./... skips testdata. Run the reference searches before
	// installing the guards that disable the existing runners.
	t.Run("Model", func(t *testing.T) {
		studyRun(t, dir, "go", "test", "-count=1", ".")
	})
	pkg := studyPackage(t, dir)
	for _, tc := range []struct{ name, fixture string }{
		{"Grow", "slices"}, {"Overlap", "overlap"}, {"Direct", "direct"},
		{"Offset", "offset"}, {"Capture", "capture"}, {"Observe", "observe"},
		{"Identity", "identity"}, {"Rebind", "rebind"},
		{"Reassign", "reassign"}, {"Publish", "publish"}, {"Replace", "replace"},
		{"Boundary", "boundary"}, {"Chain", "chain"},
		{"Links", "links"}, {"Relay", "relay"}, {"Deep", "deep"},
		{"Setup", "setup"}, {"Bulk", "bulk"},
		{"Recursive", "recursive"}, {"Diamond", "diamond"}, {"Mutual", "mutual"},
		{"Push", "push"}, {"Drop", "drop"},
		{"Exchange", "exchange"}, {"Roles", "roles"}, {"Wide", "wide"},
		{"Pop", "pop"}, {"Branches", "branches"}, {"Fork", "fork"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fn := pkg.Func(tc.name)
			if _, err := analyze(fn, ModelConfig{}); err != nil {
				t.Fatal(err)
			}
			src, err := studyFixed(fn)
			if err != nil {
				t.Fatal(err)
			}
			checkFixedStudy(t, dir, tc.fixture, src)
		})
	}
	for _, name := range []string{"Unbounded", "TooLarge", "Reinitialize", "ClearView", "BadSecond", "MapField", "EscapeField", "SaveField", "DynamicLinks"} {
		fn := pkg.Func(name)
		file := filepath.Base(fn.Prog.Fset.Position(fn.Pos()).Filename)
		if _, err := studyFixed(fn); err == nil || !strings.Contains(err.Error(), file+":") {
			t.Errorf("%s: expected source diagnostic, got %v", name, err)
		}
	}
}

func TestFixedRestoreSSA(t *testing.T) {
	const dir = "examples/race"
	fn := studyPackage(t, dir).Func("Restore")
	if _, err := analyze(fn, ModelConfig{}); err != nil {
		t.Fatal(err)
	}
	src, err := studyFixed(fn)
	if err != nil {
		t.Fatal(err)
	}
	checkFixedStudy(t, dir, "restore", src)
}

func TestFixedInitialSSA(t *testing.T) {
	const dir = "internal/ssac/testdata/slices"
	pkg := studyPackage(t, dir)
	if _, err := studyFixed(pkg.Func("ReassignArray")); err == nil || !strings.Contains(err.Error(), "initial.go:") {
		t.Fatalf("missing source diagnostic: %v", err)
	}
	checkFixedGraph(t, dir, pkg.Func("Initial"), 5, 7, 3, 3)
}
