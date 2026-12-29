package modeltest

import (
	"errors"
	"fmt"
	"testing"

	st "github.com/loov/schedtest"
)

func checkCompiled(t *testing.T) {
	m := machineSSA()
	if m.Initial.W0 != 2 {
		t.Fatal(m.Initial)
	}
	access := m.Access(m.Initial, 0)
	if access.Unknown || (access.Write != 0) != (remainingSSA == 1) {
		t.Fatal(access)
	}
	for _, opts := range []st.Options{{}, {Compact: true, Audit: true}, {Exhaustive: true}, {Reduction: st.ReductionPartialOrder, Verify: true}, {Reduction: st.ReductionDynamicOrder, Verify: true}, {Reduction: st.ReductionDPOR, Verify: true}} {
		if s := blockedState(t, m, opts); s.W0 != remainingSSA {
			t.Fatal(opts, s)
		}
	}
}

func checkCompare(t *testing.T) {
	for _, cfg := range []st.ModelConfig{{}, {Mode: st.ModelReference}, {SharedMemory: true}, {Mode: st.ModelCompare}} {
		m, err := modelSSA(cfg)
		if err != nil {
			t.Fatal(err)
		}
		blockedState(t, m, st.Options{})
	}
}

func blockedState[S comparable](t *testing.T, m st.Machine[S], opts st.Options) S {
	t.Helper()
	_, err := m.Explore(opts)
	var f *st.Failure
	if !errors.As(err, &f) || f.Cause != st.Deadlock(0) || len(f.Path) != 1 {
		t.Fatal(opts, err)
	}
	if len(f.WaitFor) != 1 || f.WaitFor[0].Actor != 0 || f.WaitFor[0].Reason != fmt.Sprintf("counter is %d", remainingSSA) {
		t.Fatal(opts, f.WaitFor)
	}
	s := m.Resume(m.Initial, f.Path[0])
	if _, n := m.Offer(s, 0); n != 0 || m.Terminal(s) != f.Cause {
		t.Fatal(opts, s)
	}
	return s
}
