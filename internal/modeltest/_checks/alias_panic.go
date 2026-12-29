package modeltest

import (
	"errors"
	"testing"

	st "github.com/loov/schedtest"
)

func aliasFault[S comparable](t *testing.T, m st.Machine[S]) st.ModelPanic {
	t.Helper()
	_, err := m.Explore(st.Options{Schedule: "0"})
	fault, ok := errors.AsType[st.ModelPanic](err)
	if !ok || m.Check(m.Resume(m.Initial, st.Choice{})) != fault {
		t.Fatal(err)
	}
	return fault
}

func checkCompiled(t *testing.T) {
	aliasFault(t, machineSSA())
}

func checkCompare(t *testing.T) {
	want := aliasFault(t, machineSSA())
	for _, cfg := range []st.ModelConfig{{}, {Mode: st.ModelCompare}} {
		ref, err := modelSSA(cfg)
		if err != nil {
			t.Fatal(cfg, err)
		}
		if got := aliasFault(t, ref); got != want {
			t.Fatalf("%v: %#v != %#v", cfg, got, want)
		}
	}
}
