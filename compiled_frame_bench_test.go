package schedtest

import (
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/loov/schedtest/internal/gosource"
	"golang.org/x/tools/go/ssa"
)

//go:embed internal/compilertest/structcase/_checks/frame_bench.go
var probeFrameBench []byte

// TestCompiledFrameBenchmarks retains binaries for benchstat and
// profiling. Set SCHEDTEST_STUDY_BUILD to stop after the graph checks.
func TestCompiledFrameBenchmarks(t *testing.T) {
	parent := os.Getenv("SCHEDTEST_STUDY_BENCH")
	if parent == "" {
		t.Skip("set SCHEDTEST_STUDY_BENCH to an output directory")
	}
	parent, err := filepath.Abs(parent)
	if err != nil {
		t.Fatal(err)
	}
	out, err := os.MkdirTemp(parent, "frames-")
	if err != nil {
		t.Fatal(err)
	}
	t.Log("results in", out)
	const bench = "-test.bench=^BenchmarkFrame(Search)?$"
	pkg := fixturePackage(structDir)
	fixture := filepath.Join(t.TempDir(), "probe.go")
	writeTestFile(t, fixture, probeFrameBench)
	dest, err := filepath.Abs(structDir + "/frame_bench_ssa_test.go")
	if err != nil {
		t.Fatal(err)
	}
	var binaries []string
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
			// The child binaries must outlive the subtest, including
			// when the output directory is on another filesystem.
			saved := label + ".test"
			if err := os.Link(bin, saved); err != nil {
				data, err := os.ReadFile(bin)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(saved, data, 0700); err != nil {
					t.Fatal(err)
				}
			}
			path := label + ".json"
			t.Log(runTestCommand(t, structDir, bin, "-test.run=^$", bench, "-test.benchtime=1x", "-frame-graph="+path))
			binaries = append(binaries, saved)

		})
	}
	if t.Failed() || os.Getenv("SCHEDTEST_STUDY_BUILD") != "" {
		return
	}
	var log strings.Builder
	for range 20 {
		for _, run := range binaries {
			data := runTestCommand(t, structDir, run, "-test.run=^$", bench, "-test.benchtime=200ms", "-test.benchmem")
			log.WriteString(data)
		}
		slices.Reverse(binaries)
	}
	writeTestFile(t, filepath.Join(out, "typed.txt"), []byte(log.String()))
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

import st "github.com/loov/schedtest"
`)
	for _, depth := range depths {
		src = fmt.Appendf(src, `
func Depth%[1]d(s *st.Scenario) {
	s.Go("tree", func(a *st.Actor) {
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
