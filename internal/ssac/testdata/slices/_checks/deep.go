package slices

import (
	st "github.com/loov/schedtest"
	"testing"
)

func checkCompiled(t *testing.T) {
	m := machineSSA()
	for _, opts := range []st.Options{{}, {Compact: true, Audit: true}, {Exhaustive: true}, {Reduction: st.ReductionPartialOrder, Verify: true}, {Reduction: st.ReductionDynamicOrder, Verify: true}, {Reduction: st.ReductionDPOR, Verify: true}} {
		got, err := m.Explore(opts)
		if err != nil || !got.Complete {
			t.Fatal(got, err)
		}
		if opts.Exhaustive && got.Runs != 1 {
			t.Fatal(got)
		}
		if !opts.Exhaustive && !opts.Verify && (got.States != 4 || got.Steps != 4 || got.Runs != 1) {
			t.Fatal(got)
		}
	}
	s := m.Initial
	for _, label := range []string{"owner", "keep", "load", "clear"} {
		s = m.Resume(s, st.Choice{Label: label})
		switch label {
		case "owner":
			if s.W0[0] != s.W0[1] || s.W3 == 0 || s.W5 == 0 || s.W4[0] != 7 {
				t.Fatal(s)
			}
		case "keep":
			if s.W0[0] != (addrSSA{}) || s.W0[1].base == 0 || s.W4[0] != 11 {
				t.Fatal(s)
			}
		default:
			if s.W1 != 11 || s.W3 != 0 || s.W5 != 0 || s.W4 != [2]int{} || s.W2 != [2]addrSSA{} {
				t.Fatal(s)
			}
		}
	}
}
