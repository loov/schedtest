package modeltest

import (
	"errors"
	"slices"
	"strings"
	"testing"

	st "github.com/loov/schedtest"
)

func checkCompiled(t *testing.T) {
	m := machineSSA()
	for _, opts := range []st.Options{{}, {Compact: true, Audit: true}, {Exhaustive: true}, {Reduction: st.ReductionEntry, Verify: true}, {Reduction: st.ReductionPartialOrder, Verify: true}, {Reduction: st.ReductionDynamicOrder, Verify: true}, {Reduction: st.ReductionDPOR, Verify: true}} {
		_, err := m.Explore(opts)
		f, ok := errors.AsType[*st.Failure](err)
		if !ok || !strings.Contains(f.Details, "overwritten at step") || len(f.CausalChain(len(f.Events))) == 0 {
			t.Fatal(opts, err)
		}
	}
}

// Check all interleavings against both model layouts. The second
// writer can overwrite the first with the same value.
func checkCompare(t *testing.T) {
	f := machineSSA()
	for _, mode := range []st.ModelMode{st.ModelOptimized, st.ModelReference, st.ModelCompare} {
		m, err := modelSSA(st.ModelConfig{SharedMemory: true, Mode: mode})
		if err != nil {
			t.Fatal(err)
		}
		// The scalar store ends with Done. The waiter must depend
		// on that step even before its next step reads the count.
		opts := st.Options{Schedule: "0,1,2,0,1,0,1,2,2"}
		_, modelErr := m.Explore(opts)
		_, compiledErr := f.Explore(opts)
		want, wok := errors.AsType[*st.Failure](modelErr)
		got, gok := errors.AsType[*st.Failure](compiledErr)
		if !wok || !gok || len(got.Events) != 9 || len(want.Events) != 9 {
			t.Fatal(mode, modelErr, compiledErr)
		}
		for i, event := range want.Events {
			if !slices.Equal(event.Causes, got.Events[i].Causes) {
				t.Fatal(mode, i+1, event.Causes, got.Events[i].Causes)
			}
		}
		var passes, faults int
		var walk func(st.ModelState, worldSSA, []st.Choice)
		walk = func(a st.ModelState, b worldSSA, path []st.Choice) {
			if want, got := m.Check(a), f.Check(b); want != got {
				t.Fatal(mode, path, want, got)
			}
			if f.Check(b) != nil {
				faults++
				return
			}
			leaf := true
			for i := range m.Actors {
				l, n := m.Offer(a, i)
				label, count := f.Offer(b, i)
				want := l
				if m.Unstarted(a, i) {
					want = st.EntryLabel(m, a, i)
				}
				if count != n || n != 0 && label != want {
					t.Fatal(mode, path, i, l, n, label, count)
				}
				for v := range n {
					leaf = false
					c := st.Choice{Actor: i, Label: l, Variant: v}
					after := m.Resume(a, c)
					c.Label = label
					walk(after, f.Resume(b, c), append(path, c))
				}
			}
			if leaf {
				passes++
			}
		}
		walk(m.Initial, f.Initial, nil)
		if passes != 56 || faults != 84 {
			t.Fatal(mode, passes, faults)
		}
	}
}
