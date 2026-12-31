package lanes

import (
	"testing"

	"github.com/loov/schedtest"
)

func TestSharedPeers(t *testing.T) {
	checkShared(t, PeerOffset)
}

func TestCasePeers(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		m, err := schedtest.Compile(PeerOffset)
		if err != nil {
			t.Fatal(err)
		}
		left, right := m.Access(m.Initial, 1), m.Access(m.Initial, 2)
		if left.Read&right.Write == 0 || right.Read&left.Write == 0 || left.Write&right.Write != 0 {
			t.Fatal("missing peer conflict", left, right)
		}
		for _, r := range []schedtest.Reduction{schedtest.ReductionNone, schedtest.ReductionPartialOrder, schedtest.ReductionDynamicOrder, schedtest.ReductionDPOR} {
			opts := schedtest.Options{Reduction: r, Verify: true}
			stats, err := m.Explore(opts)
			if err != nil || !stats.Complete {
				t.Fatal(opts, stats, err)
			}
		}
	})
}

func TestSharedWritePeers(t *testing.T) {
	checkShared(t, Other)
	checkShared(t, func(s *schedtest.Scenario) { sharedAlias(s, peerIncrement[worker]) })
}

func TestCaseWritePeers(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		for _, mode := range []schedtest.ModelMode{schedtest.ModelOptimized, schedtest.ModelCompare, schedtest.ModelReference} {
			m, err := (schedtest.ModelConfig{Mode: mode}).Compile(PeerMixed)
			if err != nil {
				t.Fatal(mode, err)
			}
			if mode != schedtest.ModelOptimized {
				got, err := m.Explore(schedtest.Options{})
				if err != nil || !got.Complete {
					t.Fatal(mode, got, err)
				}
				continue
			}
			opts := schedtest.Options{Symmetry: true, Verify: true, Compact: true, Audit: true}
			got, err := m.Explore(opts)
			if err != nil || !got.Complete || got.States != 37 || got.Steps != 73 || got.SymmetryDropped != "" {
				t.Fatal(got, err)
			}

			// A paused pointer splits a class, but a caller's edits must
			// still pass the ordinary key and representative checks.
			opts.Compact, opts.Audit = false, false
			bad := m
			bad.Canonical = func(schedtest.ModelState) schedtest.ModelState { return m.Initial }
			if _, err := bad.Explore(opts); err == nil {
				t.Fatal("merged unrelated states")
			}
			bad = m
			bad.Representative = func(schedtest.ModelState, int) bool { return false }
			if _, err := bad.Explore(opts); err == nil {
				t.Fatal("removed every representative")
			}

			for _, r := range []schedtest.Reduction{schedtest.ReductionNone, schedtest.ReductionEntry, schedtest.ReductionPartialOrder, schedtest.ReductionDynamicOrder, schedtest.ReductionDPOR} {
				got, err := m.Explore(schedtest.Options{Reduction: r, Verify: true})
				if err != nil || !got.Complete {
					t.Fatal(mode, r, got, err)
				}
			}
		}
	})
}
