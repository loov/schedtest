package structcase

import (
	"errors"
	"testing"

	st "github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/fixturetest"
)

func indexOutcomes[S comparable](t *testing.T, m st.Machine[S]) error {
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

func checkIndexFault[S comparable](t *testing.T, setup fixturetest.Setup, m st.Machine[S]) {
	t.Helper()
	want := indexOutcomes(t, m)
	for _, cfg := range []st.ModelConfig{{}, {Mode: st.ModelReference}} {
		m, err := st.ManagedFixture(cfg, setup)
		if err != nil {
			t.Fatal(err)
		}
		if got := indexOutcomes(t, m); got != want {
			t.Fatalf("%#v != %#v", got, want)
		}
	}
}

func TestIndexFaults(t *testing.T) {
	t.Run("BadSliceIndex", func(t *testing.T) { checkIndexFault(t, BadSliceIndex, snapshot_BadSliceIndex_machineSSA()) })
	t.Run("BadArrayIndex", func(t *testing.T) { checkIndexFault(t, BadArrayIndex, snapshot_BadArrayIndex_machineSSA()) })
	t.Run("BadUnsignedIndex", func(t *testing.T) { checkIndexFault(t, BadUnsignedIndex, snapshot_BadUnsignedIndex_machineSSA()) })
	t.Run("BadReboundIndex", func(t *testing.T) { checkIndexFault(t, BadReboundIndex, snapshot_BadReboundIndex_machineSSA()) })
	t.Run("BadStride", func(t *testing.T) { checkIndexFault(t, BadStride, snapshot_BadStride_machineSSA()) })
}

func TestFramedFault(t *testing.T) {
	checkIndexFault(t, FramedFault, snapshot_FramedFault_machineSSA())
}

func TestFramePairFault(t *testing.T) {
	checkIndexFault(t, FramePairFault, snapshot_FramePairFault_machineSSA())
}

// Both exits must release the lock, including the path that panics.
func TestDeferredIndex(t *testing.T) {
	fixturetest.CheckFault(t, DeferredIndex, snapshot_DeferredIndex_machineSSA, 1, func(s snapshot_DeferredIndex_worldSSA) bool { return s.Shared.X1 })
}

func TestCallbackPanic(t *testing.T) {
	fixturetest.CheckFault(t, CallbackPanic, snapshot_CallbackPanic_machineSSA, 1, func(s snapshot_CallbackPanic_worldSSA) bool { return s.Shared.X0 })
}
