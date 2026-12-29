package modeltest

import (
	"errors"
	"slices"
	"testing"

	st "github.com/loov/schedtest"
)

func checkCompiled(t *testing.T) {
	f := machineSSA()
	for _, opts := range []st.Options{{}, {Compact: true, Audit: true}, {Exhaustive: true}, {Reduction: st.ReductionPartialOrder, Verify: true}, {Reduction: st.ReductionDynamicOrder, Verify: true}, {Reduction: st.ReductionDPOR, Verify: true}} {
		_, err := f.Explore(opts)
		if _, ok := errors.AsType[st.ModelPanic](err); !ok {
			t.Fatal(opts, err)
		}
	}
}

func checkCompare(t *testing.T) {
	f := machineSSA()
	for _, cfg := range []st.ModelConfig{{}, {Mode: st.ModelCompare}, {SharedMemory: true}} {
		m, err := modelSSA(cfg)
		if err != nil {
			t.Fatal(err)
		}
		for variant := range 2 {
			a, b := m.Initial, f.Initial
			var path []st.Choice
			for range 4 {
				label, n := m.Offer(a, 0)
				l, k := f.Offer(b, 0)
				if k != n || n != 0 && label != l {
					t.Fatal(path, label, n, l, k)
				}
				if n == 0 {
					break
				}
				c := st.Choice{Label: l}
				if k == 2 {
					c.Variant = variant
				}
				path = append(path, c)
				a, b = m.Resume(a, c), f.Resume(b, c)
				if m.Check(a) != f.Check(b) {
					t.Fatal(path, m.Check(a), f.Check(b))
				}
			}
			if variant == 0 {
				if _, k := f.Offer(b, 0); k != 0 || f.Check(b) != nil {
					t.Fatal(path, b)
				}
				continue
			}
			for _, run := range []func(st.Options) (st.Stats, error){m.Explore, f.Explore} {
				_, err := run(st.Options{Schedule: st.Schedule(path)})
				var failure *st.Failure
				if !errors.As(err, &failure) || failure.Cause != f.Check(b) || !slices.Equal(failure.Path, path) {
					t.Fatal(path, err)
				}
			}
		}
	}
}
