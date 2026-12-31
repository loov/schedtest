package mutex

import (
	"testing"

	"github.com/loov/schedtest"
)

func TestLockGroups(t *testing.T) {
	t.Run("BroadcastGroups", func(t *testing.T) { checkGroups(t, snapshot_BroadcastGroups_machineSSA(), 2) })
	t.Run("Broadcast", func(t *testing.T) { checkGroups(t, snapshot_Broadcast_machineSSA(), 1) })
	t.Run("Signals", func(t *testing.T) { checkGroups(t, snapshot_Signals_machineSSA(), 1) })
	t.Run("Slots", func(t *testing.T) { checkGroups(t, snapshot_Slots_machineSSA(), 0) })
	t.Run("Counter", func(t *testing.T) { checkGroups(t, snapshot_Counter_machineSSA(), 1) })
}

func checkGroups[S comparable](t *testing.T, m schedtest.Machine[S], groups int) {
	t.Helper()
	if (m.Canonical != nil) != (groups > 0) || (m.Representative != nil) != (groups > 0) {
		t.Fatal("unexpected symmetry proof")
	}
	if groups == 0 {
		return
	}
	for _, opts := range []schedtest.Options{
		{Symmetry: true, Verify: true}, {Compact: true, Symmetry: true, Verify: true},
		{Reduction: schedtest.ReductionPartialOrder, Verify: true},
		{Reduction: schedtest.ReductionDynamicOrder, Verify: true},
		{Reduction: schedtest.ReductionDPOR, Verify: true},
		{Reduction: schedtest.ReductionEntry, Verify: true},
	} {
		if got, err := m.Explore(opts); err != nil || !got.Complete {
			t.Fatal(opts, got, err)
		}
	}
	// Keep every successor and use the identity key. Only the independent
	// swap proof can detect a duplicate initial choice for one member.
	for i := range groups {
		bad := m
		bad.Canonical = func(s S) S { return s }
		bad.Representative = nil
		bad.Offer = func(s S, a int) (string, int) {
			label, n := m.Offer(s, a)
			if a == 2*i+1 && m.Unstarted(s, a) {
				n++
			}
			return label, n
		}
		if _, err := bad.Explore(schedtest.Options{Symmetry: true, Verify: true}); schedtest.RejectedSwap(err) != 2*i {
			t.Fatal(i, err)
		}
	}
}
