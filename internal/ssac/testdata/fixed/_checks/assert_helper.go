package fixed

import (
	"errors"
	"slices"
	"strings"
	"testing"

	st "github.com/loov/schedtest"
)

func failure[S comparable](t *testing.T, m st.Machine[S], opts st.Options) (st.Violation, []st.Choice) {
	t.Helper()
	_, err := m.Explore(opts)
	f, ok := errors.AsType[*st.Failure](err)
	v, violation := errors.AsType[st.Violation](err)
	if !ok || !violation || !strings.HasSuffix(string(v), ": "+messageSSA) {
		t.Fatal(opts, err)
	}
	return v, f.Path
}

func checkCompiled(t *testing.T) {
	for _, opts := range []st.Options{{}, {Compact: true, Audit: true}, {Exhaustive: true}, {Reduction: st.ReductionDPOR, Verify: true}} {
		failure(t, machineSSA(), opts)
	}
}

func checkCompare(t *testing.T) {
	got, path := failure(t, machineSSA(), st.Options{})
	for _, cfg := range []st.ModelConfig{{}, {Mode: st.ModelReference}} {
		m, err := modelSSA(cfg)
		if err != nil {
			t.Fatal(err)
		}
		want, steps := failure(t, m, st.Options{})
		if got != want || !slices.Equal(path, steps) {
			t.Fatal(got, path, want, steps)
		}
	}
}
