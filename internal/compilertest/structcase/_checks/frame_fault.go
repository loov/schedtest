package structcase

import (
	"errors"
	"testing"

	st "github.com/loov/schedtest"
)

func outcomes[S comparable](t *testing.T, m st.Machine[S]) error {
	t.Helper()
	_, err := m.Explore(st.Options{Schedule: "0,0,0"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(st.Options{Schedule: "0,0.1,0"})
	p, ok := errors.AsType[st.ModelPanic](err)
	if !ok {
		t.Fatal(err)
	}
	return p
}

func checkCompiled(t *testing.T) { outcomes(t, machineSSA()) }

func checkCompare(t *testing.T) {
	want := outcomes(t, machineSSA())
	for _, cfg := range []st.ModelConfig{{}, {Mode: st.ModelReference}} {
		m, err := modelSSA(cfg)
		if err != nil {
			t.Fatal(err)
		}
		if got := outcomes(t, m); got != want {
			t.Fatalf("%#v != %#v", got, want)
		}
	}
}
