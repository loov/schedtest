package schedtest

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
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
import ("testing"; st "github.com/loov/schedtest")
func BenchmarkCompiledSearch%[1]s(b *testing.B){
 m:=machineSSA()
 var opts st.Options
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
 if n:=st.WorkspaceCapacity(m,opts.Compact);n>0{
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
