package selectcase

import (
	"errors"
	st "github.com/loov/schedtest"
	"testing"
)

func checkCompiled(t *testing.T) {
	m := machineSSA()
	for _, opts := range []st.Options{{}, {Compact: true, Audit: true}, {Exhaustive: true}, {Reduction: st.ReductionPartialOrder, Verify: true}, {Reduction: st.ReductionDynamicOrder, Verify: true}, {Reduction: st.ReductionDPOR, Verify: true}} {
		_, err := m.Explore(opts)
		var f *st.Failure
		if !errors.As(err, &f) || f.Cause != st.Deadlock(0) || len(f.Path) != 2 {
			t.Fatal(opts, err)
		}
		if len(f.WaitFor) != 1 || f.WaitFor[0].Actor != 0 || f.WaitFor[0].Reason != "buffer holds 1 of 1 values" {
			t.Fatal(opts, f.WaitFor)
		}
		s := m.Initial
		for _, c := range f.Path {
			s = m.Resume(s, c)
		}
		if s.W0.N != 1 || s.W0.Data[0] != 1 || m.Terminal(s) != st.Deadlock(0) {
			t.Fatal(s)
		}
	}
}
