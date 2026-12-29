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

	"github.com/loov/schedtest/internal/gosource"
	"golang.org/x/tools/go/ssa"
)

type studyTarget struct {
	dir, name, plan string
	fixed           bool
}

var studyTargets = []studyTarget{
	{"examples/race", "PageHits", "newPageHits", true},
	{"examples/indexed", "Latency", "newLatency", true},
	{"examples/selectcase", "JobResult", "newJobResult", false},
	{"examples/selectcase", "Stream", "newStream", false},
	{"examples/rowbuffer", "transferSSA", "newTransfer", true},
	{"internal/modeltest", "transfer", "", false},
	{"internal/modeltest", "sparseHeap", "", false},
}

// TestStudyBenchmarks builds each variant before running a series of
// alternating samples. Use SCHEDTEST_STUDY_BUILD to stop after the smoke
// tests and retain the binaries for profiling.
func TestStudyBenchmarks(t *testing.T) {
	parent := os.Getenv("SCHEDTEST_STUDY_BENCH")
	if parent == "" {
		t.Skip("set SCHEDTEST_STUDY_BENCH to an output directory")
	}
	out, err := os.MkdirTemp(parent, "bench-")
	if err != nil {
		t.Fatal(err)
	}
	t.Log("results in", out)
	var diag map[string]string
	if os.Getenv("SCHEDTEST_STUDY_DIAG") != "" {
		diag = studyDiagnostics(t)
	}
	targets := studyTargets
	sliceStudy := os.Getenv("SCHEDTEST_STUDY_SLICES")
	if sliceStudy == "publish" || sliceStudy == "edges" || sliceStudy == "graphs" || sliceStudy == "groups" {
		targets = nil
		names := []string{"Rebind", "Publish", "Replace"}
		if sliceStudy == "edges" {
			names = []string{"Links", "Relay", "Deep"}
		} else if sliceStudy == "graphs" {
			names = []string{"Recursive", "Push", "Mutual"}
		} else if sliceStudy == "groups" {
			names = []string{"Exchange", "Roles", "Pop"}
		}
		for _, name := range names {
			targets = append(targets, studyTarget{dir: "internal/ssac/testdata/slices", name: name, fixed: true})
		}
	} else if sliceStudy != "" {
		targets = []studyTarget{
			{dir: "internal/ssac/testdata/slices", name: "Grow", fixed: true},
			{dir: "internal/ssac/testdata/slices", name: "Capture", fixed: true},
		}
	}
	if os.Getenv("SCHEDTEST_STUDY_CALLS") != "" {
		targets = nil
		for _, name := range []string{"BranchCalls", "Recursion", "Closures"} {
			targets = append(targets, studyTarget{dir: "internal/ssac/testdata/structcase", name: name, fixed: true})
		}
		targets = append(targets, studyTarget{dir: "internal/ssac/testdata/dynamic", name: "handoffFrames", fixed: true})
	}
	if os.Getenv("SCHEDTEST_STUDY_LOOPS") != "" {
		targets = nil
		for _, name := range []string{"word", "narrow", "helper", "pointer", "slice", "nested"} {
			targets = append(targets, studyTarget{dir: "internal/ssac/testdata/loops", name: name, fixed: true})
		}
	}
	if os.Getenv("SCHEDTEST_STUDY_CHANNELS") != "" {
		// The saved channel plans explore different graphs.
		targets = nil
		for _, name := range []string{"Stream", "JobResult", "QueuedResult"} {
			targets = append(targets, studyTarget{dir: "examples/selectcase", name: name, fixed: true})
		}
	}
	var plans map[string]string
	if os.Getenv("SCHEDTEST_STUDY_ATOMICS") != "" {
		plans = studyPlanOverlay(t, atomicDir)
		targets = []studyTarget{{atomicDir, "Compete", "newContestPlan", true}}
	}
	if os.Getenv("SCHEDTEST_STUDY_MUTEXES") != "" {
		plans = studyPlanOverlay(t, mutexDir)
		targets = []studyTarget{
			{mutexDir, "Counter", "newCountPlan", true},
			{mutexDir, "MethodCounter", "newCountPlan", true},
			{mutexDir, "Reset", "newResetPlan", true},
		}
	}
	if os.Getenv("SCHEDTEST_STUDY_SETUP") != "" {
		plans = studyPlanOverlay(t, mutexDir)
		targets = []studyTarget{{mutexDir, "LoopCounter", "newCountPlan", true}}
	}
	lanes := os.Getenv("SCHEDTEST_STUDY_LANES")
	if lanes == "channels" {
		targets = []studyTarget{
			{dir: laneDir, name: "Receive", fixed: true},
			{dir: laneDir, name: "Send", fixed: true},
		}
	} else if lanes != "" {
		plans = studyPlanOverlay(t, laneDir)
		targets = []studyTarget{{laneDir, "Collect", "newCollectPlan", true}}
		if lanes == "callbacks" {
			targets = []studyTarget{{laneDir, "CallbackCollect", "newCollectPlan", true}}
		}
		if lanes == "records" {
			targets = []studyTarget{{laneDir, "LockedCollect", "newLockedPlan", true}}
		}
	}
	readers := os.Getenv("SCHEDTEST_STUDY_READERS") != ""
	if readers {
		targets = []studyTarget{
			{dir: "internal/modeltest", name: "tryBehindWriter", fixed: true},
			{dir: "internal/modeltest", name: "fusedReadUnlock", fixed: true},
		}
	}
	rows := os.Getenv("SCHEDTEST_STUDY_ROWS") != ""
	if rows {
		// The saved plan has a different graph. Use the model as
		// the reference and measure both fixed search layouts.
		targets = []studyTarget{{dir: "examples/rowbuffer", name: "transferSSA", fixed: true}}
	}
	fixedOnly := os.Getenv("SCHEDTEST_STUDY_FIXED") != ""
	if fixedOnly {
		targets = slices.DeleteFunc(slices.Clone(targets), func(x studyTarget) bool { return !x.fixed })
	}
	pkgs := map[string]*ssa.Package{}
	var w wholeStudy
	for _, target := range targets {
		pkg := pkgs[target.dir]
		if pkg == nil {
			pkg = studyPackage(t, target.dir)
			pkgs[target.dir] = pkg
		}
		if !readers {
			if err := w.add(pkg.Func(target.name), ModelConfig{}); err != nil {
				t.Fatal(err)
			}
		}
	}
	var whole map[string]string
	if !readers {
		start := time.Now()
		whole = w.overlay(t)
		t.Log("emit general", time.Since(start))
	}
	type executable struct{ dir, bin, mode, label string }
	var binaries []executable
	type block struct{ path, src string }
	blocks := map[string]block{}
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
		if _, ok := blocks[dir]; !ok && !readers {
			// Limit block generation to the scenario's own package.
			meta, err := gosource.List(dir)
			if err != nil {
				t.Fatal(err)
			}
			files, err := meta.TestFiles(meta.TestGoFiles[0])
			if err != nil {
				t.Fatal(err)
			}
			start := time.Now()
			src, n, err := GenerateBlocks(dir, files)
			if err != nil {
				t.Fatal(err)
			}
			t.Log(dir, "emit regions", time.Since(start), "bytes", len(src), "blocks", n)
			tmp := filepath.Join(t.TempDir(), "regions.go")
			studyWrite(t, tmp, src)
			if n > 0 {
				blocks[dir] = block{path("regions_ssa_test.go"), tmp}
			} else {
				blocks[dir] = block{}
			}
		}
		modes := []string{"model", "region", "whole"}
		if readers {
			modes = []string{"interpret"}
		}
		if fixedOnly {
			modes = nil
		}
		if target.plan != "" {
			modes = append(modes, "plan")
		}
		if target.fixed {
			modes = append(modes, "fixed")
		}
		if rows {
			modes = []string{"fixed", "reserved"}
			if !fixedOnly {
				modes = append(modes, "model")
			}
		}
		if sliceStudy == "reserve" && target.fixed {
			modes = []string{"fixed", "reserved"}
		}
		if target.name == "PageHits" {
			modes = append(modes, "dispatch")
		}
		if diag != nil {
			modes = []string{"region"}
		}
		for _, mode := range modes {
			edits := map[string]string{}
			init := "m,err:=st.Compile(" + target.name + ");if err!=nil{b.Fatal(err)}"
			expectedStates := 0
			switch mode {
			case "interpret":
				init = "m,err:=(st.ModelConfig{Interpret:true}).Compile(" + target.name + ");if err!=nil{b.Fatal(err)}"
			case "whole":
				edits = maps.Clone(whole)
			case "region":
				if x := blocks[dir]; x.src != "" {
					edits[x.path] = x.src
				}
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
			case "fixed", "reserved", "dispatch":
				start := time.Now()
				src, err := studyFixed(pkg.Func(target.name))
				if err != nil {
					t.Fatal(err)
				}
				t.Log(dir, "emit fixed", time.Since(start), "bytes", len(src))
				tmp := filepath.Join(t.TempDir(), "fixed.go")
				studyWrite(t, tmp, src)
				edits[path("fixed_ssa_test.go")] = tmp
				init = "m:=machineSSA()"
				if mode == "reserved" && rows {
					expectedStates = 1387 // TestStudyCompiledRowBuffer
				} else if mode == "reserved" {
					// Both graphs fit in 75 states. Give the visited map
					// this information without changing the state key.
					expectedStates = 75
				}
				if mode == "dispatch" {
					x := blocks[dir]
					edits[x.path] = x.src
					dest, err := filepath.Abs("study_storage.go")
					if err != nil {
						t.Fatal(err)
					}
					tmp := filepath.Join(t.TempDir(), "storage.go")
					studyWrite(t, tmp, []byte(studyPageStorage))
					edits[dest] = tmp
					init = "m:=dispatchSSA()"
				}
			}
			// Use the two-runner series for paired copied and compact
			// searches. The general model exposes no compact journal.
			paired := fixedOnly && (plans != nil || target.name == "PageHits")
			compact := (target.name == "Latency" || paired) && (mode == "fixed" || mode == "plan")
			if rows || dir == "examples/selectcase" {
				compact = mode == "fixed" || mode == "reserved"
			}
			var before, after, extra string
			if mode == "dispatch" {
				before = "checkDispatch(b)"
				extra = studyPageAdapter
			}
			if diag != nil {
				maps.Copy(edits, diag)
				before = "st.StudyCounts=st.StudyReport{}"
				after = `b.Logf("counts %+v",st.StudyCounts)`
			}
			src := fmt.Sprintf(studyBenchSource, pkg.Pkg.Name(), target.name, init, compact, before, after, expectedStates, lanes != "") + extra
			label := target.name + "." + mode
			start := time.Now()
			bin := studyBuild(t, dir, []byte(src), edits)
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
			stats := studyRun(t, dir, bin, "-test.run=^TestStudyCheck$", "-test.v")
			t.Log(label, "build", took, "bytes", file.Size(), "first process", time.Since(start), stats)
			binaries = append(binaries, executable{dir, bin, mode, label})
		}
	}
	if diag != nil || os.Getenv("SCHEDTEST_STUDY_BUILD") != "" {
		return
	}
	logs := map[string]*strings.Builder{}
	for round := range 20 {
		for _, run := range binaries {
			data := studyRun(t, run.dir, run.bin, "-test.run=^$", "-test.bench=^BenchmarkStudy", "-test.benchmem", "-test.benchtime=100ms")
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
		studyWrite(t, filepath.Join(out, mode+".txt"), []byte(b.String()))
	}
}

const studyBenchSource = `package %s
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
 if n:=st.StudyWorkspace(m,opts.Compact);n>0{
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
func TestStudyCheck(b *testing.T){
 %[3]s
 %[5]s
 stats,err:=m.Explore(st.Options{Compact:%[4]t,Audit:%[4]t,ExpectedStates:%[7]d,Symmetry:%[8]t})
 if err!=nil||!stats.Complete||stats.SymmetryDropped!=""{b.Fatal(stats,err)}
 %[6]s
 var bytes int64
 if m.StorageBytes!=nil{bytes=m.StorageBytes()}
 b.Log("states",stats.States,"steps",stats.Steps,"paths",stats.Runs,"bytes",bytes,"blocks",m.CompiledBlocks)
}
`

const contestSetup = `m.Initial.World.total.Value=10
m.Check=func(s contestPlanState) error {
	if s.World.flag.Value && s.World.total.Value < 11 {return st.Violation("flag before count")}
	return nil
}`

// Only historical benchmarks use generated code. Keep the executable
// separate from the machine that supplies expected test results.
func studyPlanOverlay(t *testing.T, dir string) map[string]string {
	t.Helper()
	dest, err := filepath.Abs(filepath.Join(dir, "plan_ssa_test.go"))
	if err != nil {
		t.Fatal(err)
	}
	generated := filepath.Join(t.TempDir(), "generated_test.go")
	studyRun(t, ".", "sh", "docs/compiled-overlay/reference.sh", "--plan", filepath.Base(dir), generated)
	return map[string]string{dest: generated}
}

const countCheck = `m.Check=func(s countPlanState)error{if s.World.n>3{return st.Violation("count exceeded three")};return nil}`
