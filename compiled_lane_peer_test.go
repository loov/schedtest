package schedtest

import (
	"strings"
	"testing"
)

func TestFixedLanePeer(t *testing.T) {
	pkg := loadTestPackage(t, laneDir)
	t.Run("Boundary", func(t *testing.T) {
		runGoTests(t, laneDir, "TestSharedPeers", "TestCasePeers", "TestSharedWritePeers", "TestCaseWritePeers")
	})
	for _, name := range []string{"PeerLeakWrite", "PeerAddress", "PeerLeak", "PeerFour"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "peer.go:") {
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
	for _, tc := range []struct {
		name                          string
		states, steps, reduced, edges int
	}{
		{"Other", 3, 4, 2, 2},
		{"PeerLoop", 15, 24, 9, 12},
		{"PeerMixed", 61, 123, 37, 73},
		{"PeerIncrement", 35, 60, 20, 30},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkFixedLanePartitions(t, laneDir, pkg.Func(tc.name), tc.states, tc.steps, tc.reduced, tc.edges)
		})
	}
	modelPkg := loadTestPackage(t, model)
	for i, name := range []string{"Pointer", "Index"} {
		t.Run(name, func(t *testing.T) {
			checkFixedLanePartitions(t, model, modelPkg.Func("TestLaneOther").AnonFuncs[i], 8, 12, 6, 8)
		})
	}
	indices := modelPkg.Func("TestLanesIndexUses").AnonFuncs
	for name, i := range map[string]int{"Difference": 8, "Remainder": 35} {
		t.Run(name, func(t *testing.T) { checkFixedLanePartitions(t, model, indices[i], 18, 28, 10, 14) })
	}
}
