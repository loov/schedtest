package schedtest

import (
	"os"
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
	bin := studyBuild(t, dir, src, nil)
	t.Log(studyRun(t, dir, bin, "-test.v", "-test.run=^TestTransferGraph$"))
}
