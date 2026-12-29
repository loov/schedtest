package loops

import (
	"errors"
	"testing"

	st "github.com/loov/schedtest"
)

func checkCompiled(t *testing.T) {
	m := machineSSA()
	for _, opts := range []st.Options{{}, {Compact: true, Audit: true}} {
		_, err := m.Explore(opts)
		if !errors.As(err, new(st.Limitation)) {
			t.Fatal("missing instruction limit", opts, err)
		}
	}
}

func checkCompare(t *testing.T) {
	f := machineSSA()
	m, err := modelSSA(st.ModelConfig{})
	if err != nil {
		t.Fatal(err)
	}
	var walk func(st.ModelState, worldSSA)
	walk = func(a st.ModelState, b worldSSA) {
		want, got := m.Check(a), f.Check(b)
		if want != got {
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
}
