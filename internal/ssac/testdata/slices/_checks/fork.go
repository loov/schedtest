package slices

import (
	st "github.com/loov/schedtest"
	"testing"
)

func checkCompiled(t *testing.T) {
	m := machineSSA()
	checkNativeTraces(t, Fork, m)
	for _, opts := range []st.Options{{}, {Compact: true, Audit: true}, {Exhaustive: true}, {Reduction: st.ReductionPartialOrder, Verify: true}, {Reduction: st.ReductionDynamicOrder, Verify: true}, {Reduction: st.ReductionDPOR, Verify: true}} {
		got, err := m.Explore(opts)
		if err != nil || !got.Complete {
			t.Fatal(got, err)
		}
		if opts.Exhaustive && got.Runs != 3 {
			t.Fatal(got)
		}
		if !opts.Exhaustive && !opts.Verify && (got.States != 8 || got.Steps != 8 || got.Runs != 3) {
			t.Fatal(got)
		}
	}
	for v, want := range []int{10, 7, 4} {
		s := m.Resume(m.Initial, st.Choice{Label: "owner"})
		s = m.Resume(s, st.Choice{Label: "path", Variant: v})
		if v == 0 {
			if label, n := m.Offer(s, 0); label != "keep" || n != 1 {
				t.Fatal(s)
			}
			s = m.Resume(s, st.Choice{Label: "keep"})
		}
		if label, n := m.Offer(s, 0); label != "write" || n != 1 {
			t.Fatal(s)
		}
		s = m.Resume(s, st.Choice{Label: "write"})
		if s.W1 != want {
			t.Fatal(v, s)
		}
		if v == 0 && (s.W4 != 3 || s.W6 != 0) || v != 0 && (s.W4 != 0 || s.W6 != 2) {
			t.Fatal(v, s)
		}
	}
}
