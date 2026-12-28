package schedtest

import (
	"path/filepath"
	"testing"
)

// TestStudyMatchedSchedules compares the two controls that currently
// have matched performance results. Build both machines in the example
// package so we can inspect private fields on each step.
func TestStudyMatchedSchedules(t *testing.T) {
	studyBaseline(t, "examples/race", "PageHits")
	studyBaseline(t, "examples/indexed", "Latency")
}

func TestStudyChannelOutcomes(t *testing.T) {
	for _, name := range []string{"JobResult", "QueuedResult", "Stream"} {
		studyBaseline(t, "examples/selectcase", name)
	}
}

// Keep the old standalone frame API under test while the warehouse
// example compares the original handlers with compiled scenarios.
func TestStudyCounterFrames(t *testing.T) {
	studySavedTests(t, "examples/counter", "counter_test.go", "counter_frames.txt")
}

func TestStudyBarrier(t *testing.T) {
	const dir = "examples/barrier"
	checkFixedGraph(t, dir, studyPackage(t, dir).Func("Batch"), 52, 108, 57, 630)
	studySavedTests(t, dir, "pool_sched_test.go", "barrier_checks.txt")
}

func TestStudySignal(t *testing.T) {
	const dir = "examples/signal"
	checkFixedGraph(t, dir, studyPackage(t, dir).Func("Ready"), 12, 17, 6, 7)
	studySavedTests(t, dir, "signal_sched_test.go", "signal_checks.txt")
}

func TestStudyLedger(t *testing.T) {
	const dir = "examples/ledger"
	pkg := studyPackage(t, dir)
	checkFixedGraph(t, dir, pkg.Func("Payments"), 40, 68, 31, 80)
	checkFixedGraph(t, dir, pkg.Func("Declined"), 3, 3, 2, 2)
	studySavedTests(t, dir, "ledger_sched_test.go", "ledger_checks.txt")
}

func TestStudyMailbox(t *testing.T) {
	const dir = "examples/mailbox"
	pkg := studyPackage(t, dir)
	checkFixedGraph(t, dir, pkg.Func("Ready"), 9, 13, 5, 6)
	checkFixedGraph(t, dir, pkg.Func("Contended"), 115, 304, 190, 7092)
	checkFixedGraph(t, dir, pkg.Func("Timed"), 142, 308, 168, 3972)
	studySavedTests(t, dir, "mailbox_sched_test.go", "mailbox_checks.txt")
}

func studySavedTests(t *testing.T, dir, test, fixture string) {
	t.Helper()
	files := map[string]string{}
	addSavedTests(t, dir, test, fixture, files)
	bin := studyBuild(t, dir, []byte("package "+filepath.Base(dir)+"\n"), files)
	t.Log(studyRun(t, dir, bin, "-test.v"))
}

func addSavedTests(t *testing.T, dir, test, fixture string, files map[string]string) {
	t.Helper()
	addExamplePlan(t, dir, files)
	dest, err := filepath.Abs(filepath.Join(dir, test))
	if err != nil {
		t.Fatal(err)
	}
	frames, err := filepath.Abs(filepath.Join("internal/ssac/testdata/baseline", fixture))
	if err != nil {
		t.Fatal(err)
	}
	files[dest] = frames

}

func studyBaseline(t *testing.T, dir, name string) {
	t.Run(name, func(t *testing.T) {
		code, err := studyFixed(studyPackage(t, dir).Func(name))
		if err != nil {
			t.Fatal(err)
		}
		path, err := filepath.Abs(filepath.Join(dir, "baseline_ssa_test.go"))
		if err != nil {
			t.Fatal(err)
		}
		file, err := filepath.Abs("internal/ssac/testdata/baseline/" + name + ".txt")
		if err != nil {
			t.Fatal(err)
		}
		over := map[string]string{path: file}
		addExamplePlan(t, dir, over)
		guardRunners(t, over)
		bin := studyBuild(t, dir, code, over)
		t.Log(studyRun(t, dir, bin, "-test.v", "-test.run=^TestBaseline$"))
	})
}

// Keep the frozen schedgen output out of the example and all ordinary
// builds. Only the historical comparisons need these constructors.
func addExamplePlan(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	dest, err := filepath.Abs(filepath.Join(dir, "plan_ssa_test.go"))
	if err != nil {
		t.Fatal(err)
	}
	src, err := filepath.Abs(filepath.Join("internal/ssac/testdata/baseline", filepath.Base(dir)+"_plan.txt"))
	if err != nil {
		t.Fatal(err)
	}
	files[dest] = src
}
