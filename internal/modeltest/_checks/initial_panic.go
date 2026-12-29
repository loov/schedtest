package modeltest

import (
	"errors"
	"testing"

	st "github.com/loov/schedtest"
)

func variants[S comparable](t *testing.T, m st.Machine[S]) [2]error {
	t.Helper()
	s := m.Resume(m.Initial, st.Choice{})
	if _, n := m.Offer(s, 0); n != 2 {
		t.Fatal(n)
	}
	var failures [2]error
	for i := range failures {
		err := m.Check(m.Resume(s, st.Choice{Variant: i}))
		if _, ok := errors.AsType[st.ModelPanic](err); ok != (firstFailsSSA || i == 1) || !ok && err != nil {
			t.Fatal(i, err)
		}
		failures[i] = err
	}
	return failures
}

func checkCompiled(t *testing.T) {
	variants(t, machineSSA())
}

func checkCompare(t *testing.T) {
	want := variants(t, machineSSA())
	for _, cfg := range []st.ModelConfig{{}, {Mode: st.ModelCompare}} {
		m, err := modelSSA(cfg)
		if err != nil {
			t.Fatal(err)
		}
		if got := variants(t, m); got != want {
			t.Fatal(cfg, got, want)
		}
	}
}
