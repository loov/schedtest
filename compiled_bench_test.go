package schedtest

import (
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/loov/schedtest/internal/compiler/flow"
	"github.com/loov/schedtest/internal/gosource"
	"golang.org/x/tools/go/ssa"
)

// TestCompiledBenchmarks builds each search once. Use Go's benchmark
// flags on the saved binaries to choose samples, duration and profiles.
func TestCompiledBenchmarks(t *testing.T) {
	out := benchmarkDirectory(t, "search")
	for _, group := range []struct {
		dir    string
		setups []string
	}{
		{"examples/race", []string{"PageHits"}},
		{"examples/indexed", []string{"Latency"}},
		{"examples/rowbuffer", []string{"transferFixed"}},
		{"examples/selectcase", []string{"JobResult", "QueuedResult", "Stream"}},
		{mutexDir, []string{"Counter", "MethodCounter", "LoopCounter", "Reset", "Signals", "Broadcast", "MethodWait"}},
		{atomicDir, []string{"Compete"}},
		{laneDir, []string{"Collect", "CallbackCollect", "LockedCollect", "Receive", "Send"}},
		{structDir, []string{"BranchCalls", "Recursion", "Closures"}},
		{dynamicDir, []string{"handoffFrames"}},
		{loopDir, []string{"word", "narrow", "helper", "pointer", "slice", "nested"}},
		{sliceDir, []string{"Grow", "Capture", "Rebind", "Publish", "Replace", "Links", "Relay", "Deep", "Recursive", "Push", "Mutual", "Exchange", "Roles", "Pop"}},
		{modelDir, []string{"tryBehindWriter", "fusedReadUnlock"}},
	} {
		pkg := fixturePackage(group.dir)
		for _, name := range group.setups {
			t.Run(name, func(t *testing.T) {
				fn := pkg(t).Func(name)
				if fn == nil {
					t.Fatalf("missing setup %s in %s", name, group.dir)
				}
				src, err := compileSnapshot(fn)
				if err != nil {
					t.Fatal(err)
				}
				var reserve int
				switch name {
				case "transferFixed":
					reserve = 1387
				case "Grow", "Capture":
					reserve = 75
				}
				files := map[string]string{}
				addFixtureSource(t, group.dir, files, "snapshot", src)
				bench := fmt.Appendf(nil, searchBenchmark, name, reserve, group.dir == laneDir, fn.Pkg.Pkg.Name())
				bin := buildMachineTest(t, group.dir, bench, files)
				t.Log(runTestCommand(t, group.dir, bin, "-test.run=^$", "-test.bench=^BenchmarkCompiledSearch"+name+"$", "-test.benchtime=1x"))
				saveBenchmark(t, bin, filepath.Join(out, name+".test"))
			})
		}
	}
}

func benchmarkDirectory(t *testing.T, suite string) string {
	t.Helper()
	root := os.Getenv("SCHEDTEST_BENCH_DIR")
	if root == "" {
		t.Skip("set SCHEDTEST_BENCH_DIR to save benchmark binaries")
	}
	parent, err := filepath.Abs(root)
	if err != nil {
		t.Fatal(err)
	}
	out, err := os.MkdirTemp(parent, suite+"-")
	if err != nil {
		t.Fatal(err)
	}
	t.Log("results in", out)
	return out
}

func saveBenchmark(t *testing.T, bin, saved string) {
	t.Helper()
	if os.Link(bin, saved) == nil {
		return
	}
	data, err := os.ReadFile(bin)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(saved, data, 0700); err != nil {
		t.Fatal(err)
	}
}

const searchBenchmark = `package %[4]s
import ("testing"; "github.com/loov/schedtest")
func BenchmarkCompiledSearch%[1]s(b *testing.B){
 m:=machineSSA()
 var opts schedtest.Options
 bench:=func(b *testing.B){
 first,err:=m.Explore(opts)
 if err!=nil||!first.Complete||first.SymmetryDropped!=""{b.Fatal(first,err)}
 if opts.Compact{
 audit:=opts
 audit.Audit=true
 if got,err:=m.Explore(audit);err!=nil||got!=first{b.Fatal(got,err)}
 }
 b.ReportAllocs()
 for b.Loop(){
 got,err:=m.Explore(opts)
 if err!=nil||got!=first{b.Fatal(got,err)}
 }
 b.ReportMetric(float64(first.Steps),"steps/op")
 if n:=schedtest.WorkspaceCapacity(m,opts.Compact);n>0{
 b.ReportMetric(float64(n),"B/workspace")
 }
 }
 run:=func(b *testing.B){
 opts.Compact=false
 b.Run("copy",bench)
 opts.Compact=true
 b.Run("compact",bench)
 }
 if %[3]t{
 b.Run("full",run);opts.Symmetry=true;b.Run("symmetric",run)
 }else{run(b)}
 if %[2]d>0{
 opts.ExpectedStates=%[2]d
 b.Run("reserved",run)
 }
}
`

//go:embed internal/compilertest/structcase/_checks/frame_bench.go
var probeFrameBench []byte

// Save each frame benchmark alongside its reachable graph.
func TestCompiledFrameBenchmarks(t *testing.T) {
	out := benchmarkDirectory(t, "frames")
	const bench = "-test.bench=^BenchmarkFrame(Search)?$"
	pkg := fixturePackage(structDir)
	fixture := filepath.Join(t.TempDir(), "probe.go")
	writeTestFile(t, fixture, probeFrameBench)
	dest, err := filepath.Abs(structDir + "/frame_bench_ssa_test.go")
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name  string
		steps int
	}{
		{"FramedCalls", 36},
		{"Trees", 5},
		{"DeepTree", 66},
		{"StackTreeChoice", 68},
		{"StackTreeRoots", 144},
		{"DeepSum", 18},
		{"StackChoice", 18},
		{"StackTupleCallers", 196},
		{"Recursion", 75},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src, err := compileSnapshot(pkg(t).Func(tc.name))
			if err != nil {
				t.Fatal(err)
			}
			src = fmt.Appendf(src, "\nconst nameSSA,stepsSSA,sourceBytesSSA=%q,%d,%d\n", tc.name, tc.steps, len(src))
			over := map[string]string{dest: fixture}

			bin := buildMachineTest(t, structDir, src, over)
			label := filepath.Join(out, tc.name)
			saveBenchmark(t, bin, label+".test")
			path := label + ".json"
			t.Log(runTestCommand(t, structDir, bin, "-test.run=^$", bench, "-test.benchtime=1x", "-frame-graph="+path))
		})
	}
}

func depthPackage(t testing.TB, src []byte) *ssa.Package {
	t.Helper()
	meta, err := gosource.List(structDir)
	if err != nil {
		t.Fatal(err)
	}
	files, err := meta.Files("recursive.go", false)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(meta.Dir, "depth_bench_test.go")
	pkg, err := loadOverlay(meta, append(files, path), map[string][]byte{path: src})
	if err != nil {
		t.Fatal(err)
	}
	if pkg.Func("twiceRec") == nil {
		t.Fatal("missing recursive helper")
	}
	return pkg
}

// Give the same helper a literal initial depth at each call site.
func depthFixtures(t testing.TB, depths ...int) *ssa.Package {
	t.Helper()
	src := []byte(`package structcase

import "github.com/loov/schedtest"
`)
	for _, depth := range depths {
		src = fmt.Appendf(src, `
func Depth%[1]d(s *schedtest.Scenario) {
	s.Go("tree", func(a *schedtest.Actor) {
		if twiceRec(a, %[1]d) != 1 << %[1]d {
			a.Fatal("wrong tree")
		}
	})
}
`, depth)
	}
	return depthPackage(t, src)
}

// Both trees used to require expanding every call during compilation.
func TestCompiledFrameDepth(t *testing.T) {
	pkg := depthFixtures(t, 10, 11)
	for _, depth := range []int{10, 11} {
		fn := pkg.Func(fmt.Sprintf("Depth%d", depth))
		code, err := compileSnapshot(fn)
		if err != nil {
			t.Fatal(err)
		}
		checkTransitionAllocs(t, structDir, code, len(fn.Params), 1+(1<<depth))
	}
}

// Measure layout analysis and Go emission starting from the same
// analyzed scenario. Exclude loading SSA and building the Go binary.
func BenchmarkFrameDepth(b *testing.B) {
	depths := []int{1, 3, 6, 8, 9, 10}
	pkg := depthFixtures(b, depths...)
	for _, depth := range depths {
		fn := pkg.Func(fmt.Sprintf("Depth%d", depth))
		a, err := analyze(fn, ModelConfig{})
		if err != nil {
			b.Fatal(err)
		}
		b.Run(fmt.Sprintf("depth=%d", depth), func(b *testing.B) { benchmarkFrameCompiler(b, fn, &a) })
	}
}

// Include the straight scalar tree as a control for the cost of
// proving that additional exits and pointer returns can share a body.
func BenchmarkFrameAnalysis(b *testing.B) {
	pkg := loadTestPackage(b, structDir)
	for _, tc := range []struct{ setup, helper string }{
		{"DeepTree", "twiceRec"},
		{"SilentTree", "silentChild"},
		{"MixedExitDepths", "mixedExit"},
		{"DeepTreeRoots", "treeEnds"},
		{"PointerDepth", "rotateDepth"},
		{"PointerResults", "crossDepth"},
		{"SilentRoot", "silentRoot"},
	} {
		fn, target := pkg.Func(tc.setup), pkg.Func(tc.helper)
		if fn == nil || target == nil {
			b.Fatal("missing recursive fixture", tc.setup)
		}
		a, err := analyze(fn, ModelConfig{})
		if err != nil {
			b.Fatal(err)
		}
		b.Run(tc.setup, func(b *testing.B) {
			benchmarkFrameCompiler(b, fn, &a)
		})
	}
}

func benchmarkFrameCompiler(b *testing.B, fn *ssa.Function, a *analysis) {
	b.ReportAllocs()
	var size int
	for b.Loop() {
		src, err := emitSnapshot(fn, a)
		if err != nil {
			b.Fatal(err)
		}
		size = len(src)
	}
	b.ReportMetric(float64(size), "B/source")
}

// A recursive helper should have a single SSA body regardless of the
// number of branches or the argument at its first call.
func TestCompiledDepthAnalysis(t *testing.T) {
	pkg := fixturePackage(structDir)
	for _, tc := range []struct{ setup, helper string }{
		{"Trees", "twiceRec"},
		{"DeepTree", "twiceRec"},
		{"DeepSum", "sumDepth"},
		{"StackTreeChoice", "foldTree"},
		{"Recursion", "descend"},
		{"StackTreeRoots", "treeEnds"},
		{"SilentTree", "silentChild"},
		{"SilentRoot", "silentRoot"},
		{"MixedExitDepths", "mixedExit"},
		{"ChosenExit", "chooseExit"},
		{"ChannelTree", "twiceRec"},
		{"PointerDepth", "rotateDepth"},
		{"PointerResults", "crossDepth"},
		{"DeepTreeRoots", "treeEnds"},
		{"ForwardTreeRoot", "treeEnds"},
		{"GuardPrefix", "beforeGuard"},
	} {
		t.Run(tc.setup, func(t *testing.T) {
			fn, target := pkg(t).Func(tc.setup), pkg(t).Func(tc.helper)
			cfg, err := typedSettings(fn)
			if err != nil {
				t.Fatal(err)
			}
			visits := 0
			order := cfg.Operands
			cfg.Operands = func(f *ssa.Function) (*flow.Order, error) {
				if f == target {
					visits++
				}
				return order(f)
			}
			if _, err := cfg.Machine(fn); err != nil {
				t.Fatal(err)
			}
			if visits != 1 {
				t.Fatalf("analyzed %v %d times", target, visits)
			}
		})
	}
}

// TestCompiledTransitionAllocs measures the generated machine alone.
// Search allocates its own work queues, path and visited table.
func TestCompiledTransitionAllocs(t *testing.T) {
	if os.Getenv("SCHEDTEST_STUDY_ALLOCS") == "" {
		t.Skip("set SCHEDTEST_STUDY_ALLOCS to measure compiled transitions")
	}
	check := func(dir, setup string, steps int) {
		t.Run(setup, func(t *testing.T) {
			fn := loadTestPackage(t, dir).Func(setup)
			code, err := compileSnapshot(fn)
			if err != nil {
				t.Fatal(err)
			}
			checkTransitionAllocs(t, dir, code, len(fn.Params), steps)
		})
	}
	check("examples/race", "PageHits", 2804)
	check("examples/indexed", "Latency", 2994)
	check("examples/rowbuffer", "transferFixed", 4332)
	for _, tc := range []struct {
		pkg, setup string
		steps      int
	}{
		{"structcase", "WrappedCallback", 9},
		{"structcase", "RebindElement", 8},
		{"lanes", "PeerOffset", 112},
		{"selectcase", "DeferredHelper", 18},
		{"selectcase", "AtomicClose", 26},
		{"caseinput", "Drain", 18},
		{"selectcase", "Initial", 5},
		{"selectcase", "Disabled", 5},
		{"setupcallback", "CapturedLoop", 21},
		{"setupcallback", "PollTwice", 7},
		{"progress", "Responses", 2},
		{"maps", "Alias", 7},
		{"maps", "Nested", 12},
		{"maps", "LocalRange", 12},
		{"maps", "Borrow", 5},
		{"maps", "Totals", 7},
		{"dynamic", "exercise", 7},
		{"clock", "Variable", 104},
		{"clock", "Pending", 110},
		{"clock", "Controlled", 70},
		{"clock", "Ticking", 210},
	} {
		check("internal/compilertest/"+tc.pkg, tc.setup, tc.steps)
	}
}

func checkTransitionAllocs(t *testing.T, dir string, code []byte, params, steps int) {
	t.Helper()
	pkg := filepath.Base(dir)
	if params == 1 {
		code = append(code, "\nfunc initialSSA()(schedtest.Machine[worldSSA],error){return machineSSA(),nil}\n"...)
	} else {
		code = append(code, "\nfunc initialSSA()(schedtest.Machine[worldSSA],error){return machineSSA(&input{Count:1,Limit:100})}\n"...)
	}
	src := fmt.Sprintf(`package %s
import (
 "testing"
 "github.com/loov/schedtest/internal/fixturetest"
)
func TestTransitions(t *testing.T){fixturetest.Transitions(t,initialSSA,%d)}
`, pkg, steps)
	over := map[string]string{}
	addFixtureSource(t, dir, over, "transitions", []byte(src))
	bin := buildMachineTest(t, dir, code, over)
	t.Log(requireTest(t, dir, bin, "TestTransitions"))
}
