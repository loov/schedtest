package schedtest

import (
	"os/exec"
	"strings"
	"testing"
)

func TestRunBenchmark(t *testing.T) {
	guardBoundary(t, map[string]string{})
	t.Setenv("SCHEDTEST_SSA_CACHE", t.TempDir())
	t.Setenv("BOUNDARY_SELECT", "1")
	t.Setenv("BOUNDARY_MASK", "")
	// Each alternative must select only its own children. The parent
	// launches once, even though Go repeats the measured benchmarks.
	out, err := testBoundary(t, "-run=^$", "-short", "-bench=^BenchmarkCounter$|^BenchmarkRows$/(left|excluded)$", "-skip=Rows/excluded", "-benchtime=3x", "-benchmem", "-count=2", "-cpu=1,2", ".", "-args", "-enabled")
	if err != nil {
		t.Fatal(err, out)
	}
	want := map[string]int{"BenchmarkCounter": 2, "BenchmarkCounter-2": 2, "BenchmarkRows/left": 2, "BenchmarkRows/left-2": 2}
	for line := range strings.SplitSeq(out, "\n") {
		f := strings.Fields(line)
		if len(f) < 2 || !strings.HasPrefix(f[0], "Benchmark") {
			continue
		}
		if want[f[0]] <= 0 || f[1] != "3" || !strings.Contains(line, "ns/op") || !strings.Contains(line, "allocs/op") {
			t.Fatal(line, out)
		}
		want[f[0]]--
	}
	for name, n := range want {
		if n != 0 {
			t.Errorf("%s missing %d samples\n%s", name, n, out)
		}
	}
	if strings.Count(out, "checks/op") != 4 || strings.Count(out, "rows/op") != 4 || strings.Count(out, "schedtest: building compiled tests") != 1 {
		t.Fatal(out)
	}

	// Without -v the Go tool still needs the actual result line. Let
	// testing calibrate this one and check ReportAllocs without -benchmem.
	cmd := exec.CommandContext(t.Context(), "go", "test", "-run=^$", "-bench=^BenchmarkCounter$", "-benchtime=20ms", ".")
	cmd.Dir = boundaryDir
	log, err := cmd.CombinedOutput()
	if err != nil || strings.Count(string(log), "ns/op") != 1 || !strings.Contains(string(log), "checks/op") || !strings.Contains(string(log), "allocs/op") {
		t.Fatalf("%v\n%s", err, log)
	}
}

func TestRunBenchmarkResult(t *testing.T) {
	t.Setenv("SCHEDTEST_SSA_CACHE", t.TempDir())
	for _, tc := range []struct{ mode, want string }{
		{"missing", "compiled benchmark BenchmarkResult failed"},
		{"cleanup", "benchmark cleanup failed"},
		{"incomplete", "compiled benchmark BenchmarkResult failed"},
		{"skip", "intentional benchmark skip"},
		{"scenario", "map with scalar keys and values"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			t.Setenv("BOUNDARY_MASK", tc.mode)
			out, err := testBoundary(t, "-run=^$", "-bench=^BenchmarkResult$", "-benchtime=3x", ".")
			if (err == nil) != (tc.mode == "skip") || !strings.Contains(out, tc.want) || strings.Contains(out, "ns/op") {
				t.Fatal(err, out)
			}
		})
	}
}
