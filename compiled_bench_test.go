package schedtest

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/tools/go/ssa"
)

type benchmarkTarget struct {
	dir, name, plan string
	fixed           bool
}

var benchmarkTargets = []benchmarkTarget{
	{"examples/race", "PageHits", "newPageHits", true},
	{"examples/indexed", "Latency", "newLatency", true},
	{"examples/selectcase", "JobResult", "newJobResult", false},
	{"examples/selectcase", "Stream", "newStream", false},
	{"examples/rowbuffer", "transferFixed", "newTransfer", true},
	{modelDir, "transfer", "", false},
	{modelDir, "sparseHeap", "", false},
}

// TestCompiledBenchmarks builds each variant before running a series of
// alternating samples. Use SCHEDTEST_STUDY_BUILD to stop after the smoke
// tests and retain the binaries for profiling.
func TestCompiledBenchmarks(t *testing.T) {
	parent := os.Getenv("SCHEDTEST_STUDY_BENCH")
	if parent == "" {
		t.Skip("set SCHEDTEST_STUDY_BENCH to an output directory")
	}
	out, err := os.MkdirTemp(parent, "bench-")
	if err != nil {
		t.Fatal(err)
	}
	t.Log("results in", out)
	targets := benchmarkTargets
	sliceBenchmark := os.Getenv("SCHEDTEST_STUDY_SLICES")
	if sliceBenchmark == "publish" || sliceBenchmark == "edges" || sliceBenchmark == "graphs" || sliceBenchmark == "groups" {
		targets = nil
		names := []string{"Rebind", "Publish", "Replace"}
		if sliceBenchmark == "edges" {
			names = []string{"Links", "Relay", "Deep"}
		} else if sliceBenchmark == "graphs" {
			names = []string{"Recursive", "Push", "Mutual"}
		} else if sliceBenchmark == "groups" {
			names = []string{"Exchange", "Roles", "Pop"}
		}
		for _, name := range names {
			targets = append(targets, benchmarkTarget{dir: sliceDir, name: name, fixed: true})
		}
	} else if sliceBenchmark != "" {
		targets = []benchmarkTarget{
			{dir: sliceDir, name: "Grow", fixed: true},
			{dir: sliceDir, name: "Capture", fixed: true},
		}
	}
	if os.Getenv("SCHEDTEST_STUDY_CALLS") != "" {
		targets = nil
		for _, name := range []string{"BranchCalls", "Recursion", "Closures"} {
			targets = append(targets, benchmarkTarget{dir: structDir, name: name, fixed: true})
		}
		targets = append(targets, benchmarkTarget{dir: dynamicDir, name: "handoffFrames", fixed: true})
	}
	if os.Getenv("SCHEDTEST_STUDY_LOOPS") != "" {
		targets = nil
		for _, name := range []string{"word", "narrow", "helper", "pointer", "slice", "nested"} {
			targets = append(targets, benchmarkTarget{dir: loopDir, name: name, fixed: true})
		}
	}
	if os.Getenv("SCHEDTEST_STUDY_CHANNELS") != "" {
		// The saved channel plans explore different graphs.
		targets = nil
		for _, name := range []string{"Stream", "JobResult", "QueuedResult"} {
			targets = append(targets, benchmarkTarget{dir: "examples/selectcase", name: name, fixed: true})
		}
	}
	var plans map[string]string
	if os.Getenv("SCHEDTEST_STUDY_ATOMICS") != "" {
		plans = baselineOverlay(t, atomicDir)
		targets = []benchmarkTarget{{atomicDir, "Compete", "newContestPlan", true}}
	}
	if os.Getenv("SCHEDTEST_STUDY_MUTEXES") != "" {
		plans = baselineOverlay(t, mutexDir)
		targets = []benchmarkTarget{
			{mutexDir, "Counter", "newCountPlan", true},
			{mutexDir, "MethodCounter", "newCountPlan", true},
			{mutexDir, "Reset", "newResetPlan", true},
		}
	}
	if os.Getenv("SCHEDTEST_STUDY_SETUP") != "" {
		plans = baselineOverlay(t, mutexDir)
		targets = []benchmarkTarget{{mutexDir, "LoopCounter", "newCountPlan", true}}
	}
	lanes := os.Getenv("SCHEDTEST_STUDY_LANES")
	if lanes == "channels" {
		targets = []benchmarkTarget{
			{dir: laneDir, name: "Receive", fixed: true},
			{dir: laneDir, name: "Send", fixed: true},
		}
	} else if lanes != "" {
		plans = baselineOverlay(t, laneDir)
		targets = []benchmarkTarget{{laneDir, "Collect", "newCollectPlan", true}}
		if lanes == "callbacks" {
			targets = []benchmarkTarget{{laneDir, "CallbackCollect", "newCollectPlan", true}}
		}
		if lanes == "records" {
			targets = []benchmarkTarget{{laneDir, "LockedCollect", "newLockedPlan", true}}
		}
	}
	readers := os.Getenv("SCHEDTEST_STUDY_READERS") != ""
	if readers {
		targets = []benchmarkTarget{
			{dir: modelDir, name: "tryBehindWriter", fixed: true},
			{dir: modelDir, name: "fusedReadUnlock", fixed: true},
		}
	}
	rows := os.Getenv("SCHEDTEST_STUDY_ROWS") != ""
	if rows {
		// The saved plan has a different graph. Use the model as
		// the reference and measure both fixed search layouts.
		targets = []benchmarkTarget{{dir: "examples/rowbuffer", name: "transferFixed", fixed: true}}
	}
	typed := os.Getenv("SCHEDTEST_STUDY_TYPED") != ""
	if typed {
		targets = []benchmarkTarget{
			{dir: "examples/race", name: "PageHits", fixed: true},
			{dir: "examples/indexed", name: "Latency", fixed: true},
			{dir: "examples/rowbuffer", name: "transferFixed", fixed: true},
			{dir: mutexDir, name: "Counter", fixed: true},
			{dir: mutexDir, name: "MethodCounter", fixed: true},
			{dir: mutexDir, name: "Reset", fixed: true},
			{dir: mutexDir, name: "Signals", fixed: true},
			{dir: mutexDir, name: "Broadcast", fixed: true},
			{dir: mutexDir, name: "MethodWait", fixed: true},
			{dir: atomicDir, name: "Compete", fixed: true},
			{dir: laneDir, name: "Collect", fixed: true},
			{dir: structDir, name: "BranchCalls", fixed: true},
			{dir: loopDir, name: "word", fixed: true},
			{dir: loopDir, name: "narrow", fixed: true},
			{dir: loopDir, name: "helper", fixed: true},
			{dir: loopDir, name: "pointer", fixed: true},
			{dir: loopDir, name: "slice", fixed: true},
			{dir: loopDir, name: "nested", fixed: true},
			{dir: "examples/selectcase", name: "JobResult", fixed: true},
			{dir: "examples/selectcase", name: "QueuedResult", fixed: true},
			{dir: "examples/selectcase", name: "Stream", fixed: true},
		}
	}
	targets = slices.DeleteFunc(slices.Clone(targets), func(x benchmarkTarget) bool { return !x.fixed })
	pkgs := map[string]*ssa.Package{}

	for _, target := range targets {
		pkg := pkgs[target.dir]
		if pkg == nil {
			pkg = loadTestPackage(t, target.dir)
			pkgs[target.dir] = pkg
		}
	}
	type executable struct{ dir, bin, mode, label string }
	var binaries []executable
	for _, target := range targets {
		dir := target.dir
		pkg := pkgs[dir]
		path := func(base string) string {
			p, err := filepath.Abs(filepath.Join(dir, base))
			if err != nil {
				t.Fatal(err)
			}
			return p
		}
		var modes []string
		if target.plan != "" {
			modes = append(modes, "plan")
		}
		if target.fixed {
			modes = append(modes, "fixed")
		}
		if rows {
			modes = []string{"fixed", "reserved"}
		}
		if sliceBenchmark == "reserve" && target.fixed {
			modes = []string{"fixed", "reserved"}
		}
		if typed {
			modes = []string{"fixed", "typed"}
		}
		for _, mode := range modes {
			edits := map[string]string{}
			init := "m,err:=st.Compile(" + target.name + ");if err!=nil{b.Fatal(err)}"
			expectedStates := 0
			switch mode {
			case "plan":
				if dir == "examples/selectcase" || dir == "examples/indexed" || dir == "examples/race" || dir == "examples/rowbuffer" {
					addExamplePlan(t, dir, edits)
				}
				init = "m:=" + target.plan + "().Machine"
				maps.Copy(edits, plans)
				if target.plan == "newContestPlan" {
					init += ";" + contestSetup
				}
				if plans != nil && target.plan == "newCountPlan" {
					init += ";" + countCheck
				}
			case "fixed", "reserved", "typed":
				start := time.Now()
				compile := compileFixedSetup
				if mode == "typed" {
					compile = typedBenchmark
				}
				src, err := compile(pkg.Func(target.name))
				if err != nil {
					t.Fatal(err)
				}
				t.Log(dir, "emit", mode, time.Since(start), "bytes", len(src))
				tmp := filepath.Join(t.TempDir(), "fixed.go")
				writeTestFile(t, tmp, src)
				edits[path("fixed_ssa_test.go")] = tmp
				init = "m:=machineSSA()"
				if mode == "reserved" && rows {
					expectedStates = 1387 // TestCompiledRowBuffer
				} else if mode == "reserved" {
					// Both graphs fit in 75 states. Give the visited map
					// this information without changing the state key.
					expectedStates = 75
				}
			}
			// Use the two-runner series for paired copied and compact
			// searches. The general model exposes no compact journal.
			paired := (plans != nil || target.name == "PageHits")
			compact := (target.name == "Latency" || paired) && (mode == "fixed" || mode == "plan")
			if rows || dir == "examples/selectcase" {
				compact = mode == "fixed" || mode == "reserved"
			}
			src := fmt.Sprintf(benchmarkSource, pkg.Pkg.Name(), target.name, init, compact || typed, "", "", expectedStates, dir == laneDir)
			label := target.name + "." + mode
			start := time.Now()
			bin := buildMachineTest(t, dir, []byte(src), edits)
			took := time.Since(start)
			file, err := os.Stat(bin)
			if err != nil {
				t.Fatal(err)
			}
			saved := filepath.Join(out, label+".test")
			if err := os.Link(bin, saved); err != nil {
				data, err := os.ReadFile(bin)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(saved, data, 0700); err != nil {
					t.Fatal(err)
				}
			}
			start = time.Now()
			stats := requireTest(t, dir, bin, "TestCompiledCheck")
			t.Log(label, "build", took, "bytes", file.Size(), "first process", time.Since(start), stats)
			binaries = append(binaries, executable{dir, bin, mode, label})
		}
	}
	if os.Getenv("SCHEDTEST_STUDY_BUILD") != "" {
		return
	}
	logs := map[string]*strings.Builder{}
	for round := range 20 {
		for _, run := range binaries {
			data := runTestCommand(t, run.dir, run.bin, "-test.run=^$", "-test.bench=^BenchmarkStudy", "-test.benchmem", "-test.benchtime=100ms")
			if logs[run.mode] == nil {
				logs[run.mode] = new(strings.Builder)
			}
			logs[run.mode].WriteString(data)
			if round == 0 {
				t.Log(run.label, data)
			}
		}
		slices.Reverse(binaries)
	}
	for mode, b := range logs {
		writeTestFile(t, filepath.Join(out, mode+".txt"), []byte(b.String()))
	}
}

const benchmarkSource = `package %s
import("testing";st "github.com/loov/schedtest")
func BenchmarkStudy%[2]s(b *testing.B){
 %[3]s
 opts:=st.Options{ExpectedStates:%[7]d}
 bench:=func(b *testing.B){
 first,err:=m.Explore(opts)
 if err!=nil||!first.Complete||first.SymmetryDropped!=""{b.Fatal(first,err)}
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
 if %[4]t{
 b.Run("copy",bench);opts.Compact=true;b.Run("compact",bench)
 }else{bench(b)}
 }
 if %[8]t{
 b.Run("full",run);opts.Compact=false;opts.Symmetry=true;b.Run("symmetric",run)
 }else{run(b)}
}
func TestCompiledCheck(b *testing.T){
 %[3]s
 %[5]s
 stats,err:=m.Explore(st.Options{Compact:%[4]t,Audit:%[4]t,ExpectedStates:%[7]d,Symmetry:%[8]t})
 if err!=nil||!stats.Complete||stats.SymmetryDropped!=""{b.Fatal(stats,err)}
 %[6]s
 var bytes int64
 if m.StorageBytes!=nil{bytes=m.StorageBytes()}
 b.Log("states",stats.States,"steps",stats.Steps,"paths",stats.Runs,"bytes",bytes)
}
`

const contestSetup = `m.Initial.World.total.Value=10
m.Check=func(s contestPlanState) error {
	if s.World.flag.Value && s.World.total.Value < 11 {return st.Violation("flag before count")}
	return nil
}`

// Only historical benchmarks use generated code. Keep the executable
// separate from the machine that supplies expected test results.
func baselineOverlay(t *testing.T, dir string) map[string]string {
	t.Helper()
	dest, err := filepath.Abs(filepath.Join(dir, "plan_ssa_test.go"))
	if err != nil {
		t.Fatal(err)
	}
	generated := filepath.Join(t.TempDir(), "generated_test.go")
	runTestCommand(t, ".", "sh", "internal/compiler/testdata/reference.sh", "--plan", filepath.Base(dir), generated)
	data, err := os.ReadFile(generated)
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, generated, adaptHistoricalPlan(t, generated, data))
	return map[string]string{dest: generated}
}

const countCheck = `m.Check=func(s countPlanState)error{if s.World.n>3{return st.Violation("count exceeded three")};return nil}`
