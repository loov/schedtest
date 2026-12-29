package fixed

import (
	"errors"
	"slices"
	"strings"
	"testing"

	st "github.com/loov/schedtest"
)

func violation[S comparable](t *testing.T, m st.Machine[S], opts st.Options) (st.Violation, []st.Choice) {
	t.Helper()
	_, err := m.Explore(opts)
	var failure *st.Failure
	var v st.Violation
	if !errors.As(err, &failure) || !errors.As(failure.Cause, &v) {
		t.Fatal(opts, err)
	}
	return v, failure.Path
}

func checkCompiled(t *testing.T) {
	m := machineSSA()
	for _, opts := range []st.Options{{}, {Compact: true, Audit: true}, {Exhaustive: true}, {Reduction: st.ReductionPartialOrder, Verify: true}, {Reduction: st.ReductionDynamicOrder, Verify: true}, {Reduction: st.ReductionDPOR, Verify: true}} {
		violation(t, m, opts)
	}
	if _, err := m.Explore(st.Options{Schedule: "0,0"}); err != nil {
		t.Fatal(err)
	}
	for i, tc := range []struct {
		schedule, message string
		count             int
	}{
		{"0,0.1", "", 0}, {"0,0.2", "count 2 9223372036854775808 false", 2}, {"0,0.3,0", "prior=1 byte=int8 ready=true %", 1},
	} {
		v, path := violation(t, m, st.Options{Schedule: tc.schedule})
		if !strings.HasSuffix(string(v), ": "+tc.message) {
			t.Fatal(i, v)
		}
		s := m.Initial
		for _, c := range path {
			s = m.Resume(s, c)
		}
		if s.W0 != tc.count || m.Check(s) != v {
			t.Fatal(path, s)
		}
	}
}
func checkCompare(t *testing.T) {
	f := machineSSA()
	for _, cfg := range []st.ModelConfig{{}, {Mode: st.ModelCompare}} {
		m, err := cfg.Compile(Assert)
		if err != nil {
			t.Fatal(err)
		}
		for _, schedule := range []string{"0,0.1", "0,0.2", "0,0.3,0"} {
			v, path := violation(t, m, st.Options{Schedule: schedule})
			other, got := violation(t, f, st.Options{Schedule: st.Schedule(path)})
			if v != other || !slices.Equal(path, got) {
				t.Fatal(v, other, path, got)
			}
		}
	}
}
