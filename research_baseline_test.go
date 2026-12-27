package schedtest

import (
	"path/filepath"
	"testing"
)

// TestStudyMatchedSchedules compares the two controls that currently
// have matched performance results. Build both machines in the example
// package so we can inspect private fields on each step.
func TestStudyMatchedSchedules(t *testing.T) {
	for _, tc := range []struct{ dir, name string }{
		{"examples/race", "PageHits"},
		{"examples/indexed", "Latency"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, err := studyFixed(studyPackage(t, tc.dir).Func(tc.name))
			if err != nil {
				t.Fatal(err)
			}
			path, err := filepath.Abs(filepath.Join(tc.dir, "baseline_ssa_test.go"))
			if err != nil {
				t.Fatal(err)
			}
			file, err := filepath.Abs("internal/ssac/testdata/baseline/" + tc.name + ".txt")
			if err != nil {
				t.Fatal(err)
			}
			over := map[string]string{path: file}
			guardRunners(t, over)
			bin := studyBuild(t, tc.dir, code, over)
			t.Log(studyRun(t, tc.dir, bin, "-test.v", "-test.run=^TestBaseline$"))
		})
	}
}
