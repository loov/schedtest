package schedtest

import (
	"os"
	"testing"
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
