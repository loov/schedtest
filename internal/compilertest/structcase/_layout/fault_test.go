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
	t.Run("BadSliceIndex", func(t *testing.T) { checkIndexFault(t, BadSliceIndex, fixed_BadSliceIndex_machineSSA()) })
	t.Run("BadArrayIndex", func(t *testing.T) { checkIndexFault(t, BadArrayIndex, fixed_BadArrayIndex_machineSSA()) })
	t.Run("BadUnsignedIndex", func(t *testing.T) { checkIndexFault(t, BadUnsignedIndex, fixed_BadUnsignedIndex_machineSSA()) })
	t.Run("BadReboundIndex", func(t *testing.T) { checkIndexFault(t, BadReboundIndex, fixed_BadReboundIndex_machineSSA()) })
	t.Run("BadStride", func(t *testing.T) { checkIndexFault(t, BadStride, fixed_BadStride_machineSSA()) })
}

func TestFramedFault(t *testing.T) {
	t.Run("inline", func(t *testing.T) { checkIndexFault(t, FramedFault, fixed_FramedFault_machineSSA()) })
	t.Run("frame", func(t *testing.T) { checkIndexFault(t, FramedFault, frame_FramedFault_machineSSA()) })
}

func TestFramePairFault(t *testing.T) {
	t.Run("inline", func(t *testing.T) { checkIndexFault(t, FramePairFault, fixed_FramePairFault_machineSSA()) })
	t.Run("frame", func(t *testing.T) { checkIndexFault(t, FramePairFault, frame_FramePairFault_machineSSA()) })
}

// Both exits must release the lock, including the path that panics.
func TestDeferredIndex(t *testing.T) {
	fixturetest.CheckFault(t, DeferredIndex, fixed_DeferredIndex_machineSSA, 1, func(s fixed_DeferredIndex_worldSSA) bool { return s.W1 })
}

func TestCallbackPanic(t *testing.T) {
	t.Run("inline", func(t *testing.T) {
		fixturetest.CheckFault(t, CallbackPanic, fixed_CallbackPanic_machineSSA, 1, func(s fixed_CallbackPanic_worldSSA) bool { return s.W0 })
	})
	t.Run("frame", func(t *testing.T) {
		fixturetest.CheckFault(t, CallbackPanic, frame_CallbackPanic_machineSSA, 1, func(s frame_CallbackPanic_worldSSA) bool { return s.W0 })
	})
}
