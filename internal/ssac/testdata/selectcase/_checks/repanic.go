package selectcase

import (
	"errors"
	"slices"
	"testing"

	st "github.com/loov/schedtest"
)

func replacementExit[S comparable](t *testing.T, m st.Machine[S], exit int) *st.Failure {
	t.Helper()
	s := m.Initial
	var path []st.Choice
	for i, label := range stepsSSA {
		got, n := m.Offer(s, 0)
		c := st.Choice{Label: label}
		if i == 1 {
			c.Variant = exit
		}
		if got != label || n <= c.Variant || m.Check(s) != nil {
			t.Fatal(exit, got, n, s)
		}
		path = append(path, c)
		s = m.Resume(s, c)
		if w, ok := any(s).(worldSSA); ok && storesSSA != nil && observedSSA(w) != storesSSA[i] {
			t.Fatal(exit, i, w)
		}
	}
	if _, n := m.Offer(s, 0); n != 0 {
		t.Fatal(exit, n, s)
	}
	_, err := m.Explore(st.Options{Schedule: st.Schedule(path)})
	f, ok := errors.AsType[*st.Failure](err)
	if !ok || !slices.Equal(f.Path, path) || f.Cause != m.Check(s) {
		t.Fatal(exit, err, s)
	}
	if _, ok := errors.AsType[st.ModelPanic](f.Cause); !ok {
		t.Fatal(f)
	}
	return f
}

func checkCompiled(t *testing.T) {
	m := machineSSA()
	want := replacementExit(t, m, 0)
	for v := 1; v < variantsSSA; v++ {
		if got := replacementExit(t, m, v); got.Cause != want.Cause {
			t.Fatal(got, want)
		}
	}
	for _, opts := range []st.Options{{Compact: true, Audit: true}, {Exhaustive: true}, {Reduction: st.ReductionEntry, Verify: true}, {Reduction: st.ReductionPartialOrder, Verify: true}, {Reduction: st.ReductionDynamicOrder, Verify: true}, {Reduction: st.ReductionDPOR, Verify: true}} {
		_, err := m.Explore(opts)
		f, ok := errors.AsType[*st.Failure](err)
		if !ok || f.Cause != want.Cause {
			t.Fatal(opts, err)
		}
	}
}

func checkCompare(t *testing.T) {
	for _, cfg := range []st.ModelConfig{{}, {Mode: st.ModelCompare}} {
		m, err := modelSSA(cfg)
		if err != nil {
			t.Fatal(err)
		}
		for v := range variantsSSA {
			want := replacementExit(t, m, v)
			got := replacementExit(t, machineSSA(), v)
			if want.Cause != got.Cause || !slices.Equal(want.Path, got.Path) {
				t.Fatal(want, got)
			}
		}
	}
	// The shared-memory model may insert access steps on the way
	// to the same replacement. Its final panic must survive reduction.
	m, err := modelSSA(st.ModelConfig{SharedMemory: true})
	if err != nil {
		t.Fatal(err)
	}
	want := replacementExit(t, machineSSA(), 0)
	for _, r := range []st.Reduction{st.ReductionNone, st.ReductionEntry, st.ReductionPartialOrder, st.ReductionDynamicOrder, st.ReductionDPOR} {
		_, err = m.Explore(st.Options{Reduction: r, Verify: r != st.ReductionNone})
		got, ok := errors.AsType[*st.Failure](err)
		if !ok || got.Cause != want.Cause {
			t.Fatal(r, got, err)
		}
	}
}
