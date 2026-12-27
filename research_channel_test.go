package schedtest

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/loov/schedtest/internal/ssac"
)

// TestStudyChannelSchedules records the scheduling semantics a compiled
// channel operation must match. The saved plan needs its own build
// because its constructor and state are private to the example.
func TestStudyChannelSchedules(t *testing.T) {
	const dir = "examples/selectcase"
	src, err := os.ReadFile("internal/ssac/testdata/fixed/channels.txt")
	if err != nil {
		t.Fatal(err)
	}
	bin := studyBuild(t, dir, src, nil)
	studyRun(t, dir, bin, "-test.run=^TestChannelSchedules$")
}

func TestFixedChannelSSA(t *testing.T) {
	const dir = "examples/selectcase"
	pkg := studyPackage(t, dir)
	for _, tc := range []struct {
		name                     string
		states, steps, runs, all int
	}{
		{"Stream", 22, 34, 13, 122},
		{"JobResult", 18, 32, 16, 39},
		{"QueuedResult", 20, 33, 16, 39},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fn := pkg.Func(tc.name)
			if _, err := analyze(fn, ModelConfig{}); err != nil {
				t.Fatal(err)
			}
			code, err := ssac.Fixed(fn)
			if err != nil {
				t.Fatal(err)
			}
			code = fmt.Appendf(code, "\nvar setupSSA = %s\nconst statesSSA,stepsSSA,runsSSA,allSSA=%d,%d,%d,%d\n", tc.name, tc.states, tc.steps, tc.runs, tc.all)
			checkFixedStudy(t, dir, "typedchannels", code)
			fixture, err := filepath.Abs("internal/ssac/testdata/fixed/typedchannels.txt")
			if err != nil {
				t.Fatal(err)
			}
			dest, err := filepath.Abs(dir + "/check_ssa_test.go")
			if err != nil {
				t.Fatal(err)
			}
			bin := studyBuild(t, dir, code, map[string]string{dest: fixture})
			studyRun(t, dir, bin, "-test.run=^TestChannelGraph$")
		})
	}
}
