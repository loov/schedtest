package schedtest

import (
	"flag"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/loov/schedtest/internal/command"
)

// RunBenchmark runs a top-level benchmark with compiled scenarios.
// Put setup, sub-benchmarks and the measured loop inside body. The
// child handles calibration, -count and -cpu.
//
// By default the parent prints the child's results and skips its own
// measurement. Verbose and JSON output show the skip. Profiling flags
// on go test apply to the parent. Use schedtest profile to include the
// child. With CompiledTestMain the child handles profiling directly
// and reports the benchmark without a parent skip.
func RunBenchmark(b *testing.B, body func(*testing.B)) {
	b.Helper()
	if strings.Contains(b.Name(), "/") {
		b.Fatal("schedtest: call RunBenchmark at the top level and put sub-benchmarks inside it")
	}
	if compiledChild {
		// In a package-wide child the Go testing driver owns the
		// result. Only a per-test parent waits for a result file.
		if childResult == "" {
			body(b)
			return
		}
		benchmarkBody(b, body)
		return
	}
	b.StopTimer()
	filter, err := command.ChildFilter(b.Name(), flag.Lookup("test.bench").Value.String())
	if err != nil {
		b.Fatal(err)
	}
	args := []string{"-test.run=^$", "-test.bench=" + filter}
	for _, key := range []string{"test.benchtime", "test.benchmem", "test.cpu", "test.count", "test.timeout"} {
		if f := flag.Lookup(key); f != nil && f.Value.String() != "" {
			args = append(args, "-"+key+"="+f.Value.String())
		}
	}
	out, state := runBoundary(b, "benchmark", nil, args)
	if state == "" {
		b.Fatalf("schedtest: compiled benchmark %s did not run\n%s", b.Name(), out)
	}
	for len(state) > 0 {
		if !strings.HasPrefix(state, "+p") && !strings.HasPrefix(state, "+s") {
			b.Fatalf("schedtest: compiled benchmark %s failed (result %q)\n%s", b.Name(), state, out)
		}
		state = state[2:]
	}
	// The parent owns the package result. Leave all metric formatting
	// to testing, including custom units, allocation counts and rates.
	fmt.Print(strings.TrimSuffix(out, "PASS\n"))
	b.Skip("schedtest: results above are from the compiled child")
}

// Go may call the same benchmark repeatedly while calibrating b.N.
// Record each start and completion outside the measured interval, so
// TestMain cannot mask a missing callback or a failure during cleanup.
func benchmarkBody(b *testing.B, body func(*testing.B)) {
	b.Helper()
	b.StopTimer()
	f, err := os.OpenFile(childResult, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600) //nolint:forbidigo // Child build artifact outside the source overlay.
	if err != nil {
		b.Fatal("schedtest: cannot start compiled benchmark:", err)
	}
	if _, err := f.WriteString("+"); err != nil {
		f.Close()
		b.Fatal(err)
	}
	b.Cleanup(func() {
		result := "p"
		if b.Failed() {
			result = "f"
		} else if b.Skipped() {
			result = "s"
		}
		if _, err := f.WriteString(result); err != nil {
			b.Error(err)
		}
		if err := f.Close(); err != nil {
			b.Error(err)
		}
	})
	b.ResetTimer()
	b.StartTimer()
	body(b)
}
