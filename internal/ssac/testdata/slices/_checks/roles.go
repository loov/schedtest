package slices

import (
	st "github.com/loov/schedtest"
	"testing"
)

func checkCompiled(t *testing.T) {
	m := machineSSA()
	checkNativeTraces(t, Roles, m)
	for _, opts := range []st.Options{{}, {Compact: true, Audit: true}, {Exhaustive: true}, {Reduction: st.ReductionPartialOrder, Verify: true}, {Reduction: st.ReductionDynamicOrder, Verify: true}, {Reduction: st.ReductionDPOR, Verify: true}} {
		got, err := m.Explore(opts)
		if err != nil || !got.Complete {
			t.Fatal(got, err)
		}
		if opts.Exhaustive && got.Runs != 5040 {
			t.Fatal(got)
		}
		if !opts.Exhaustive && !opts.Verify && (got.States != 235 || got.Steps != 573 || got.Runs != 344) {
			t.Fatal(got)
		}
	}
	for i, want := range []string{"add[0]", "add[1]", "actor2", "actor2"} {
		label, n := m.Offer(m.Initial, i)
		if label != want || n != 1 {
			t.Fatal(i, label, n)
		}
		s := m.Resume(m.Initial, st.Choice{Actor: i, Label: label})
		label, n = m.Offer(s, i)
		write := uint64(1)
		if i == 2 {
			write = 2
			if label != "pick" || n != 2 {
				t.Fatal(i, label, n)
			}
		} else if label != "commit" || n != 1 {
			t.Fatal(i, label, n)
		}
		if a := m.Mutation.Access(&s, i); a.Unknown || a.Write != write {
			t.Fatal(i, a)
		}
		if a := m.Access(s, i); a.Read != 3 {
			t.Fatal(i, a)
		}
	}
	bad := m.Initial
	bad.W1 = 4
	second := m.Check(bad)
	bad.W0 = 4
	first := m.Check(bad)
	bad.W1 = 0
	if second == nil || first == nil || first == second || first != m.Check(bad) {
		t.Fatal(first, second)
	}
}
