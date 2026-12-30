package schedtest

import (
	"errors"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/scanner"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"testing"

	"github.com/loov/schedtest/internal/compiler"
	"github.com/loov/schedtest/internal/typed"
	"golang.org/x/tools/go/ssa"
)

type typedFixture struct {
	name   string
	checks machineChecks
}

func TestTypedRace(t *testing.T) {
	checkTyped(t, "examples/race", false, []typedFixture{{"PageHits", graph(1120, 2804, 1688, 0)}})
}

func TestTypedMutex(t *testing.T) {
	checkTyped(t, mutexDir, false, []typedFixture{{"Counter", graph(53, 99, 47, 168)}, {"Reset", graph(59, 139, 83, 630)}})
}

func TestTypedLoops(t *testing.T) {
	checkTyped(t, loopDir, false, []typedFixture{
		{"writeHelper", graph(1, 1, 1, 1)},
		{"paired", graph(15, 24, 10, 20)},
		{"updates", graph(71, 118, 52, 140)},
		{"capturedBound", graph(4, 4, 3, 3)},
		{"branch", graph(11, 13, 3, 3)},
		{"reset", graph(6, 7, 2, 2)},
		{"word", graph(2, 2, 1, 1)},
		{"helper", graph(2, 2, 1, 1)},
	})
}

func TestTypedContinuations(t *testing.T) {
	checkTyped(t, structDir, false, []typedFixture{
		{"StackWrite", graph(10, 13, 5, 5)},
		{"SharedReturns", graph(35, 35, 8, 8)},
		{"StackTreeChoice", graph(47, 68, 25, 27)},
		{"StackCallers", graph(57, 97, 44, 110)},
		{"ActorEntries", graph(17, 33, 17, 30)},
		{"BranchLoop", graph(10, 13, 4, 4)},
		{"FramedCalls", graph(29, 36, 8, 8)},
		{"Ignored", graph(19, 25, 7, 8)},
		{"GuardedTree", graph(13, 15, 3, 3)},
		{"Recursion", graph(61, 75, 15, 15)},
		{"Trees", graph(5, 5, 1, 1)},
		{"DeepTree", graph(66, 66, 1, 1)},
		{"Multi", graph(20, 23, 4, 4)},
		{"Mutual", graph(1, 1, 1, 1)},
		{"DeepSum", graph(18, 18, 1, 1)},
		{"SwapDepths", graph(5, 5, 1, 1)},
		{"GuardPrefix", graph(3, 3, 1, 1)},
		{"ReturnGuard", graph(3, 3, 1, 1)},
	})
}

func TestTypedSharedMemory(t *testing.T) {
	checkTyped(t, loopDir, true, []typedFixture{{"paired", graph(47, 64, 18, 36)}, {"capturedBound", graph(16, 16, 3, 3)}})
	checkTyped(t, structDir, true, []typedFixture{{"StackWrite", graph(18, 27, 11, 21)}})
}

func checkTyped(t *testing.T, dir string, shared bool, fixtures []typedFixture) {
	pkg := loadTestPackage(t, dir)
	files := map[string]string{}
	var d fixtureDriver
	var roots []*ssa.Function
	ids := make([][]string, len(fixtures))
	for i, tc := range fixtures {
		fn := pkg.Func(tc.name)
		prefix := fmt.Sprintf("typed%d_", i)
		code, err := (typed.Config{Depth: 20, SharedMemory: shared}).Compile(fn, prefix+"worldSSA")
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		checkStandalone(t, fn, code)
		src := typedMachine(fn, code)
		if shared {
			src.Line("func @modelSSA(cfg @st.ModelConfig)(@st.Machine[@st.ModelState],error){cfg.SharedMemory=true;return cfg.Compile(%s)}", fn.Name())
		} else {
			src = append(src, modelFactory(fn)...)
		}
		addFixtureSource(t, dir, files, prefix+"layout", src.Bind(prefix))
		ids[i], _ = d.bind(prefix, fn, tc.checks)
		roots = append(roots, fn)
	}
	addManagedReference(t, dir, files, roots...)
	bin := d.build(t, dir, pkg.Pkg.Name(), files)
	for i, tc := range fixtures {
		t.Run(tc.name, func(t *testing.T) { runChecks(t, dir, bin, tc.name, ids[i]) })
	}
}

// Compile and run outside the schedtest module. The isolated program
// receives only its generated Go declarations and the test driver.
func TestTypedStandalone(t *testing.T) {
	pkg := loadTestPackage(t, structDir)
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "go.mod"), []byte("module standalone\n\ngo 1.26\n"))
	loops := loadTestPackage(t, loopDir)
	fixed := loadTestPackage(t, "internal/compilertest/fixed")
	mutex := loadTestPackage(t, mutexDir)
	race := loadTestPackage(t, "examples/race")
	for _, fn := range []*ssa.Function{
		pkg.Func("GuardedTree"), pkg.Func("Increasing"), pkg.Func("FramePairFault"),
		fixed.Func("HelperArg"), loops.Func("spin"), loops.Func("limitEdge"),
		race.Func("PageHits"), race.Func("Restore"), mutex.Func("Double"), mutex.Func("Cycle"),
	} {
		name := fn.Name()
		code, err := (typed.Config{Depth: 1}).Compile(fn, name)
		if err != nil {
			t.Fatal(err)
		}
		writeTestFile(t, filepath.Join(dir, name+".go"), append([]byte("package standalone\n"), code...))
	}
	driver, err := os.ReadFile("internal/typed/testdata/standalone_test.go")
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(dir, "standalone_test.go"), driver)
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "")
	t.Setenv("GOPROXY", "off")
	checkOverlaySuite(t, dir, "TestStackLimit", "TestSnapshot", "TestFaults", "TestSpin", "TestInstructionLimit", "TestSharedCounters", "TestMutexExits")
}

func TestTypedRejections(t *testing.T) {
	pkg := loadTestPackage(t, structDir)
	for _, name := range []string{"FrameAddresses", "RecordPointer", "ConditionalDefer", "Fields"} {
		t.Run(name, func(t *testing.T) {
			fn := pkg.Func(name)
			src, err := (typed.Config{Depth: 8}).Compile(fn, "State")
			d, ok := errors.AsType[*scanner.Error](err)
			if len(src) != 0 || !ok || !d.Pos.IsValid() || d.Pos.Filename == "" {
				t.Fatalf("want source rejection for %s, got %v", fn, err)
			}
		})
	}
}

// Only the adapter imports schedtest. The snapshot itself needs no importer.
func checkStandalone(t *testing.T, fn *ssa.Function, code []byte) {
	t.Helper()
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "generated.go", "package standalone\n"+string(code), 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := new(types.Config).Check("standalone", fset, []*ast.File{file}, nil); err != nil {
		t.Fatalf("%s: %v\n%s", fn, err, code)
	}
}

func typedMachine(fn *ssa.Function, code []byte) compiler.Source {
	var src compiler.Source
	src.Line("package %s", fn.Pkg.Pkg.Name())
	src.Line("import @st %q", "github.com/loov/schedtest")
	src.Line("%s", code)
	src.Line(`func @machineSSA() @st.Machine[@worldSSA] {
  var initial @worldSSA
  initial.Init()
  access:=func(s *@worldSSA,id int)@st.Access{
   if s.HasShared(){return @st.Access{Write:1}}
   return @st.Access{}
  }
  m := @st.Machine[@worldSSA]{
   Initial:initial,
   Terminal:func(w @worldSSA)error{
    for i:=range w.Actors{if !w.Actors[i].Done(){return @st.Deadlock(i)}}
    return nil
   },
   Actors: len(initial.Actors),
   Access: func(s @worldSSA,id int)@st.Access{return access(&s,id)},
   Mutation: &@st.Mutation[@worldSSA]{
    Bind: func(j *@st.Journal,w *@worldSSA){
     if w.HasShared(){@st.TrackPart(j,&w.Shared)}
     for i:=range w.Actors{@st.TrackPart(j,&w.Actors[i])}
    },
    Offer: (*@worldSSA).Offer,
    Access: access,
    Apply: func(s *@worldSSA,c @st.Choice){s.Resume(c.Actor,c.Variant)},
   },
   Offer: func(s @worldSSA, id int)(string,int){return s.Offer(id)},
   Resume: func(s @worldSSA,c @st.Choice) @worldSSA {s.Resume(c.Actor,c.Variant);return s},
   Check: func(w @worldSSA)error {
    for i:=range w.Actors{
     s:=&w.Actors[i]
     if s.Limited {return @st.Limitation("typed execution limit")}
     msg,panicType,assertion:=s.Fault()
     if assertion {return @st.Violation(msg)}
     if panicType!="" {return @st.NewModelPanic(msg,panicType)}
     if msg!=""{return @st.Fault(msg)}
    }
    if site:=w.Invariant();site!=""{return @st.Violation(site)}
    return nil
   },
  }
  labels:=make([]string,m.Actors)
  for i:=range labels{labels[i],_=m.Initial.Offer(i)}
  @st.BindLabels(&m,labels)
  @st.BindEntry(&m,nil)
  initial.Predicates(func(name string,cover bool,f func(*@worldSSA)bool){
   @st.BindPredicate(&m,name,func(s @worldSSA)bool{return f(&s)},cover)
  })
  return m
 }`)
	return src
}

func typedBenchmark(fn *ssa.Function) ([]byte, error) {
	code, err := (typed.Config{Depth: 20}).Compile(fn, "worldSSA")
	if err != nil {
		return nil, err
	}
	return format.Source(typedMachine(fn, code).Bind(""))
}

// Compare the same source sites across compiler changes, independently
// of the fixed layout selector. Emission alone is not a successful build.
func TestTypedCoverage(t *testing.T) {
	if os.Getenv("SCHEDTEST_STUDY_TYPED") == "" {
		t.Skip("set SCHEDTEST_STUDY_TYPED to survey typed snapshots")
	}
	var results testInventory
	t.Cleanup(func() { results.report(t, "typed") })
	dirs, err := filepath.Glob("examples/*")
	if err != nil {
		t.Fatal(err)
	}
	var built, analyzed int
	for _, dir := range append(dirs, modelDir) {
		info, err := os.Stat(dir)
		if err != nil {
			t.Fatal(err)
		}
		if !info.IsDir() {
			continue
		}
		t.Run(dir, func(t *testing.T) {
			pkg := loadTestPackage(t, dir)
			programScopes.Store(pkg.Prog, newScopes(pkg.Prog))
			defer programScopes.Delete(pkg.Prog)
			visitScenarios(pkg, func(fn *ssa.Function) {
				if len(fn.Params) != 1 || fn.Signature.Variadic() || fn.Signature.Results().Len() != 0 || fn.TypeParams().Len() != 0 || len(fn.FreeVars) != 0 {
					return
				}
				r := inventorySite(fn)
				defer func() { results = append(results, r) }()
				if _, err := analyzeFixture(fn); err != nil {
					r.Outcome, r.Diagnostic = "analysis-error", err.Error()
					return
				}
				analyzed++
				code, err := (typed.Config{Depth: 20}).Compile(fn, "Snapshot")
				if err != nil {
					r.Outcome, r.Diagnostic = "rejected", err.Error()
					return
				}
				r.Outcome = "build-failure"
				checkStandalone(t, fn, code)
				r.Outcome = "built"
				built++
			})
		})
	}
	t.Logf("%d source sites, %d analyzed, %d typed snapshots type-checked", len(results), analyzed, built)
}
