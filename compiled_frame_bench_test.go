package schedtest

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestCompiledFrameBenchmarks retains matched binaries for benchstat and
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
	const dir = "internal/ssac/testdata/structcase"
	const bench = "-test.bench=^BenchmarkFrame(Search)?$"
	pkg := loadTestPackage(t, dir)
	fixture, err := filepath.Abs("internal/ssac/testdata/fixed/framebench.txt")
	if err != nil {
		t.Fatal(err)
	}
	dest, err := filepath.Abs(dir + "/frame_bench_ssa_test.go")
	if err != nil {
		t.Fatal(err)
	}
	type executable struct{ bin, mode string }
	var binaries []executable
	for _, tc := range []struct {
		name, helper string
		steps        int
	}{
		{"FramedCalls", "pick", 36},
		{"Trees", "twiceRec", 5},
		{"DeepTree", "twiceRec", 66},
		{"StackTreeChoice", "foldTree", 68},
		{"StackTreeRoots", "treeEnds", 144},
		{"DeepSum", "sumDepth", 18},
		{"StackChoice", "sumDepth", 18},
		{"StackTupleCallers", "tupleDepth", 196},
		{"Recursion", "descend", 75},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fn, target := pkg.Func(tc.name), pkg.Func(tc.helper)
			if fn == nil || target == nil {
				t.Fatal("missing scenario or frame target")
			}
			var graph []byte
			for _, mode := range []string{"inline", "explicit"} {
				a, err := analyze(fn, ModelConfig{})
				if err != nil {
					t.Fatal(err)
				}
				frame := target
				if mode == "inline" {
					frame = nil
				}
				src, err := emitFixedCalls(fn, &a, frame)
				if err != nil {
					t.Fatal(err)
				}
				src = fmt.Appendf(src, "\nconst nameSSA,stepsSSA,sourceBytesSSA=%q,%d,%d\n", tc.name, tc.steps, len(src))
				over := map[string]string{dest: fixture}

				bin := buildMachineTest(t, dir, src, over)
				label := filepath.Join(out, tc.name+"."+mode)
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
				t.Log(mode, runTestCommand(t, dir, bin, "-test.run=^$", bench, "-test.benchtime=1x", "-frame-graph="+path))
				got, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if graph != nil && !bytes.Equal(graph, got) {
					t.Fatal("different reachable graphs, compare", tc.name+".{inline,explicit}.json")
				}
				graph = got
				binaries = append(binaries, executable{saved, mode})
			}
		})
	}
	if t.Failed() || os.Getenv("SCHEDTEST_STUDY_BUILD") != "" {
		return
	}
	logs := map[string]*strings.Builder{"inline": {}, "explicit": {}}
	for range 20 {
		for _, run := range binaries {
			data := runTestCommand(t, dir, run.bin, "-test.run=^$", bench, "-test.benchtime=200ms", "-test.benchmem")
			logs[run.mode].WriteString(data)
		}
		slices.Reverse(binaries)
	}
	for mode, log := range logs {
		writeTestFile(t, filepath.Join(out, mode+".txt"), []byte(log.String()))
	}
}
