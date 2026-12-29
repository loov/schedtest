package structcase

import (
	"errors"
	"slices"
	"testing"

	st "github.com/loov/schedtest"
)

func loopExits[S comparable](t *testing.T, m st.Machine[S]) error {
	t.Helper()
	var fault error
	for offset, labels := range [][]string{
		{"caller", "offset", "loop", "loop", "complete"},
		{"caller", "offset", "loop"},
		{"caller", "offset"},
	} {
		s := m.Initial
		var path []st.Choice
		for i, label := range labels {
			got, n := m.Offer(s, 0)
			c := st.Choice{Label: label}
			if i == 1 {
				c.Variant = offset
			}
			if label != got || c.Variant >= n || m.Check(s) != nil {
				t.Fatal(offset, path, got, n, m.Check(s))
			}
			path = append(path, c)
			s = m.Resume(s, c)
		}
		if _, n := m.Offer(s, 0); n != 0 {
			t.Fatal(offset, path, n)
		}
		_, err := m.Explore(st.Options{Schedule: st.Schedule(path)})
		if offset == 2 {
			f, ok := errors.AsType[*st.Failure](err)
			if !ok || !slices.Equal(f.Path, path) || f.Cause != m.Check(s) {
				t.Fatal(path, err)
			}
			if _, ok := errors.AsType[st.ModelPanic](f.Cause); !ok {
				t.Fatal(f)
			}
			fault = f.Cause
		} else if err != nil || m.Check(s) != nil {
			t.Fatal(path, err, m.Check(s))
		}
	}
	return fault
}

func checkCompiled(t *testing.T) { loopExits(t, machineSSA()) }

func checkCompare(t *testing.T) {
	want := loopExits(t, machineSSA())
	for _, cfg := range []st.ModelConfig{{}, {Mode: st.ModelCompare}} {
		m, err := modelSSA(cfg)
		if err != nil {
			t.Fatal(err)
		}
		if got := loopExits(t, m); got != want {
			t.Fatal(got, want)
		}
	}
}
