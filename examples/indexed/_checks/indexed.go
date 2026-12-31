package indexed

import (
	"testing"

	"github.com/loov/schedtest"
)

func checkCompiled(t *testing.T) {
	m := machineSSA()
	s := m.Initial
	if len(s.Shared.X0) != 3 {
		t.Fatalf("stored %d buckets, want 3", len(s.Shared.X0))
	}
	for step, want := range []uint64{0, 0, 1, 2} {
		label, n := m.Offer(s, 0)
		access := m.Mutation.Access(&s, 0)
		if access.Unknown || access.Write != want {
			t.Errorf("%s: write %#x, unknown %v, want %#x", label, access.Write, access.Unknown, want)
		}
		before := s
		s = m.Resume(s, schedtest.Choice{Actor: 0, Label: label, Variant: n - 1})
		if step == 2 {
			diff := m.Changes(before, s)
			want := schedtest.Change{Field: "buckets[4096]", Before: "0", After: "1"}
			if s.Shared.X0[2] != 1 || len(diff) != 1 || diff[0] != want {
				t.Fatalf("buckets %v, changes %v", s.Shared.X0, diff)
			}
		}
	}
	for _, opts := range []schedtest.Options{{}, {Compact: true, Audit: true}, {Compact: true, Audit: true, Rescan: true, Verify: true}} {
		got, err := m.Explore(opts)
		if err != nil || !got.Complete || got.States != 1014 || got.Steps != 2994 {
			t.Fatal(got, err)
		}
	}
}
