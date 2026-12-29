package schedtest

import (
	"os"
	"path/filepath"
	"testing"
)

// The generated transfer state and the original setup are private
// to the example. Compare them in an ordinary test overlay there.
func TestStudyRowBufferSchedules(t *testing.T) {
	const dir = "examples/rowbuffer"
	src, err := os.ReadFile("internal/ssac/testdata/fixed/rowbuffer.txt")
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	addSavedTests(t, dir, "buffer_sched_test.go", "rowbuffer_checks.txt", files)
	dest, err := filepath.Abs(filepath.Join(dir, "study_ssa_test.go"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "check.go")
	writeTestFile(t, path, src)
	files[dest] = path
	setTestOverlay(t, files)
	studyGoTest(t, dir, "TestTransferGraph", "TestTransfer", "TestInterruptible", "TestDeadlineRace")
}

func TestStudyCompiledRowBuffer(t *testing.T) {
	const dir = "examples/rowbuffer"
	pkg := loadTestPackage(t, dir)
	checkFixedGraph(t, dir, pkg.Func("Transfer"), 1387, 4332, 2946, 0)
	checkFixedGraph(t, dir, pkg.Func("Interruptible"), 49584, 180748, 131209, 0)
}
