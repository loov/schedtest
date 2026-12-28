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
		if dir == "examples/selectcase" || dir == "examples/indexed" {
			addExamplePlan(t, dir, over)
		}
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
