package loops

import (
	"errors"
	"testing"

	st "github.com/loov/schedtest"
)

func TestSpinBudget(t *testing.T)      { checkBudget(t, spin, snapshot_spin_machineSSA) }
func TestLimitEdgeBudget(t *testing.T) { checkBudget(t, limitEdge, snapshot_limitEdge_machineSSA) }

func checkBudget[S comparable](t *testing.T, setup func(*st.Scenario), fixed func() st.Machine[S]) {
	t.Run("compiled", func(t *testing.T) {
		m := fixed()
		for _, opts := range []st.Options{{}, {Compact: true, Audit: true}} {
			_, err := m.Explore(opts)
			if !errors.As(err, new(st.Limitation)) {
				t.Fatal("missing instruction limit", opts, err)
			}
		}
	})
	t.Run("compare", func(t *testing.T) {
		f := fixed()
		m, err := st.ManagedFixture(st.ModelConfig{}, setup)
		if err != nil {
			t.Fatal(err)
		}
		var walk func(st.ModelState, S)
		walk = func(a st.ModelState, b S) {
			want, got := m.Check(a), f.Check(b)
			if (want != nil || got != nil) && (!errors.As(want, new(st.Limitation)) || !errors.As(got, new(st.Limitation))) {
				t.Fatal("check", want, got)
			}
			if want != nil {
				return
			}
			l, n := m.Offer(a, 0)
			label, k := f.Offer(b, 0)
			if n != k {
				t.Fatal("offers", n, k)
			}
			for v := range n {
				walk(m.Resume(a, st.Choice{Label: l, Variant: v}), f.Resume(b, st.Choice{Label: label, Variant: v}))
			}
		}
		walk(m.Initial, f.Initial)
	})
}
