package schedtest

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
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
	const examples = "examples/selectcase"
	const cases = "internal/ssac/testdata/selectcase"
	for _, dir := range []string{examples, cases} {
		pkg := studyPackage(t, dir)
		for _, tc := range []struct {
			path, name               string
			states, steps, runs, all int
		}{
			{examples, "Stream", 22, 34, 13, 122},
			{examples, "JobResult", 18, 32, 16, 39},
			{examples, "QueuedResult", 20, 33, 16, 39},
			{cases, "Pair", 9, 12, 5, 8},
			{cases, "Poll", 22, 35, 16, 28},
			{cases, "Closed", 4, 5, 2, 2},
			{cases, "Drain", 20, 32, 13, 39},
			{cases, "Deliver", 9, 12, 4, 6},
		} {
			if tc.path != dir {
				continue
			}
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
				checkChannelStudy(t, dir, "typedchannels", code)
			})
		}
	}
}

func TestFixedChannelLimitsSSA(t *testing.T) {
	const dir = "internal/ssac/testdata/selectcase"
	pkg := studyPackage(t, dir)
	for _, name := range []string{"Both", "CloseFirst", "Twice", "Later", "Rebind", "Alias", "Missing", "Pointers", "UserPanic"} {
		t.Run(name, func(t *testing.T) {
			if _, err := ssac.Fixed(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "program.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
	code, err := ssac.Fixed(pkg.Func("Stuck"))
	if err != nil {
		t.Fatal(err)
	}
	checkFixedStudy(t, dir, "stuck", code)
}

func TestFixedChannelReplaySSA(t *testing.T) {
	const dir = "internal/ssac/testdata/selectcase"
	fn := studyPackage(t, dir).Func("Snapshot")
	if _, err := analyze(fn, ModelConfig{}); err != nil {
		t.Fatal(err)
	}
	code, err := ssac.Fixed(fn)
	if err != nil {
		t.Fatal(err)
	}
	checkChannelStudy(t, dir, "channelreplay", code)
}

// Run the fixed search without access to the prior runners, then
// rebuild with the model available as a comparison.
func checkChannelStudy(t *testing.T, dir, fixtureName string, code []byte) {
	t.Helper()
	checkFixedStudy(t, dir, fixtureName, code)
	fixture, err := filepath.Abs("internal/ssac/testdata/fixed/" + fixtureName + ".txt")
	if err != nil {
		t.Fatal(err)
	}
	dest, err := filepath.Abs(dir + "/check_ssa_test.go")
	if err != nil {
		t.Fatal(err)
	}
	bin := studyBuild(t, dir, code, map[string]string{dest: fixture})
	studyRun(t, dir, bin, "-test.run=^TestChannelGraph$")
}
