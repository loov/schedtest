package slices

import (
	st "github.com/loov/schedtest"
	"testing"
)

func checkCompiled(t *testing.T) {
	m := machineSSA()
	checkNativeTraces(t, Branches, m)
	for _, opts := range []st.Options{{}, {Compact: true, Audit: true}, {Exhaustive: true}, {Reduction: st.ReductionPartialOrder, Verify: true}, {Reduction: st.ReductionDynamicOrder, Verify: true}, {Reduction: st.ReductionDPOR, Verify: true}} {
		got, err := m.Explore(opts)
		if err != nil || !got.Complete {
			t.Fatal(got, err)
		}
		if opts.Exhaustive && got.Runs != 46 {
			t.Fatal(got)
		}
		if !opts.Exhaustive && !opts.Verify && (got.States != 24 || got.Steps != 40 || got.Runs != 20) {
			t.Fatal(got)
		}
	}
	s := m.Resume(m.Initial, st.Choice{Label: "choose[0]"})
	if a := m.Mutation.Access(&s, 0); a.Unknown || a.Read != 0 || a.Write != 7 {
		t.Fatal(a)
	}
	no := m.Resume(s, st.Choice{Label: "path"})
	if no.W0 != 0 || no.W1 != 2 || no.W2 != 10 {
		t.Fatal(no)
	}
	yes := m.Resume(s, st.Choice{Label: "path", Variant: 1})
	if a := m.Mutation.Access(&yes, 0); a.Unknown || a.Read != 1 || a.Write != 4 {
		t.Fatal(a)
	}
	done := m.Resume(yes, st.Choice{Label: "read"})
	if done.W0 != 1 || done.W1 != 0 || done.W2 != 11 {
		t.Fatal(done)
	}
}
