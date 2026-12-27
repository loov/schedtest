package schedtest

import (
	"strings"
	"testing"
)

func TestFixedLanePeerSSA(t *testing.T) {
	pkg := studyPackage(t, laneDir)
	t.Run("Boundary", func(t *testing.T) { studyRun(t, laneDir, "go", "test", "-count=1", "-run", "Peers$", ".") })
	for _, name := range []string{"PeerWrite", "PeerAddress", "PeerLeak", "PeerFour"} {
		t.Run(name, func(t *testing.T) {
			if _, err := studyFixed(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "peer.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
	t.Run("PeerOffset", func(t *testing.T) {
		fn := pkg.Func("PeerOffset")
		checkFixedGraph(t, laneDir, fn, 47, 112, 66, 280)
		checkFixedLanePartitions(t, laneDir, fn, 47, 112, 25, 57)
	})
	for _, name := range []string{"PeerColumns", "PeerPointer"} {
		t.Run(name, func(t *testing.T) { checkFixedLanePartitions(t, laneDir, pkg.Func(name), 24, 50, 14, 25) })
	}
	const model = "internal/modeltest"
	indices := studyPackage(t, model).Func("TestLanesIndexUses").AnonFuncs
	for name, i := range map[string]int{"Difference": 8, "Remainder": 35} {
		t.Run(name, func(t *testing.T) { checkFixedLanePartitions(t, model, indices[i], 18, 28, 10, 14) })
	}
}
