package schedtest

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// TestStudyTransitionAllocs measures the generated machine alone.
// Search allocates its own work queues, path and visited table.
func TestStudyTransitionAllocs(t *testing.T) {
	if os.Getenv("SCHEDTEST_STUDY_ALLOCS") == "" {
		t.Skip("set SCHEDTEST_STUDY_ALLOCS to measure compiled transitions")
	}
	body, err := os.ReadFile("internal/ssac/testdata/fixed/transitions.txt")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		pkg, setup string
		steps      int
	}{
		{"structcase", "WrappedCallback", 9},
		{"structcase", "RebindElement", 8},
		{"lanes", "PeerOffset", 112},
		{"selectcase", "DeferredHelper", 18},
		{"selectcase", "AtomicClose", 26},
		{"caseinput", "Drain", 18},
		{"selectcase", "Initial", 5},
		{"selectcase", "Disabled", 5},
		{"setupcallback", "CapturedLoop", 21},
		{"setupcallback", "PollTwice", 7},
		{"progress", "Responses", 2},
	} {
		t.Run(tc.setup, func(t *testing.T) {
			dir := "internal/ssac/testdata/" + tc.pkg
			fn := studyPackage(t, dir).Func(tc.setup)
			code, err := studyFixed(fn)
			if err != nil {
				t.Fatal(err)
			}
			if len(fn.Params) == 1 {
				code = append(code, "\nfunc initialSSA()(st.Machine[worldSSA],error){return machineSSA(),nil}\n"...)
			} else {
				code = append(code, "\nfunc initialSSA()(st.Machine[worldSSA],error){return machineSSA(&input{Count:1,Limit:100})}\n"...)
			}
			code = fmt.Appendf(code, "const stepsSSA=%d\n", tc.steps)
			tmp := filepath.Join(t.TempDir(), "transitions.go")
			studyWrite(t, tmp, append([]byte("package "+tc.pkg+"\n"), body...))
			dest, err := filepath.Abs(filepath.Join(dir, "transitions_ssa_test.go"))
			if err != nil {
				t.Fatal(err)
			}
			over := map[string]string{dest: tmp}
			guardRunners(t, over)
			bin := studyBuild(t, dir, code, over)
			t.Log(studyRun(t, dir, bin, "-test.run=^TestTransitions$", "-test.v"))
		})
	}
}
