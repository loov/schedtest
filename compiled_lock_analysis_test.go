package schedtest

import "testing"

func TestFixedTryLockAnalysis(t *testing.T) {
	const dir = "internal/ssac/testdata/lockanalysis"
	pkg := loadTestPackage(t, dir)
	t.Run("SharedMemory", func(t *testing.T) { runGoTests(t, dir, "TestShared") })
	for _, tc := range []struct {
		name  string
		steps int
	}{
		{"Plain", 3},
		{"Writer", 5},
		{"Reader", 3},
		{"NoProbe", 2},
		{"Ignored", 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkFixedGraph(t, dir, pkg.Func(tc.name), tc.steps, tc.steps, 1, 1)
		})
	}
}
