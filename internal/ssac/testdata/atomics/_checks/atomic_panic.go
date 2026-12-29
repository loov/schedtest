package atomics

import (
	"testing"

	st "github.com/loov/schedtest"
)

func checkCompiled(t *testing.T) {
	f := machineSSA()
	for v := range 3 {
		b := f.Initial
		for i, label := range []string{"actor", "n", "atomic.StoreInt64", "atomic.StoreInt64"} {
			got, k := f.Offer(b, 0)
			c := st.Choice{Label: label}
			if i == 1 {
				c.Variant = v
			}
			if got != label || k <= c.Variant || f.Check(b) != nil {
				t.Fatal(v, i, got, k, b)
			}
			if i == 3 && b.W0 != 4 {
				t.Fatal("inner defer", b)
			}
			b = f.Resume(b, c)
		}
		if f.Check(b) == nil || b.W0 != int64(v) {
			t.Fatal("outer defer", v, b)
		}
	}
}

func checkCompare(t *testing.T) {
	f := machineSSA()
	for _, cfg := range []st.ModelConfig{{}, {Mode: st.ModelCompare}, {SharedMemory: true}} {
		m, err := cfg.Compile(Panic)
		if err != nil {
			t.Fatal(err)
		}
		for v := range 3 {
			a, b := m.Initial, f.Initial
			for i := range 4 {
				label, n := m.Offer(a, 0)
				got, k := f.Offer(b, 0)
				if label != got || n != k || n == 0 {
					t.Fatal(v, i, label, n, got, k)
				}
				c := st.Choice{Label: label}
				if i == 1 {
					c.Variant = v
				}
				a, b = m.Resume(a, c), f.Resume(b, c)
				if m.Check(a) != f.Check(b) {
					t.Fatal(v, i, m.Check(a), f.Check(b))
				}
			}
		}
	}
}
