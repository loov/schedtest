package caseinput

import (
	"testing"

	"github.com/loov/schedtest"
)

func TestActiveGroup(t *testing.T) {
	for _, n := range []int{1, 2, 3} {
		m, err := snapshot_GrowingGroup_machineSSA(n)
		if err != nil {
			t.Fatal(err)
		}
		if m.Actors != n+2 {
			t.Fatal(n, m.Actors)
		}
		if got, err := m.Explore(schedtest.Options{Symmetry: true, Verify: true}); err != nil || !got.Complete {
			t.Error(n, got, err)
		}
	}
}
