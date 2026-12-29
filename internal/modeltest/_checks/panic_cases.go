package modeltest

import (
	"errors"
	"slices"
	"testing"

	st "github.com/loov/schedtest"
)

func escapedSSA[S comparable](t *testing.T, m st.Machine[S], schedule string) *st.Failure {
	t.Helper()
	_, err := m.Explore(st.Options{Schedule: schedule})
	var f *st.Failure
	var p st.ModelPanic
	if !errors.As(err, &f) || !errors.As(f.Cause, &p) {
		t.Fatal(schedule, err)
	}
	return f
}

func checkCompiled(t *testing.T) {
	for _, n := range casesSSA {
		m, err := machineSSA(n)
		if err != nil {
			t.Fatal(n, err)
		}
		f := escapedSSA(t, m, "")
		s := m.Initial
		for _, c := range f.Path {
			s = m.Resume(s, c)
		}
		if m.Check(s) != f.Cause {
			t.Fatal(n, f, s)
		}
	}
}

func checkCompare(t *testing.T) {
	for _, n := range casesSSA {
		f, err := machineSSA(n)
		if err != nil {
			t.Fatal(n, err)
		}
		for _, cfg := range []st.ModelConfig{{}, {Mode: st.ModelCompare}} {
			m, err := st.CompileLiteral(cfg, sourceSSA, offsetSSA, n)
			if err != nil {
				t.Fatal(n, err)
			}
			a := escapedSSA(t, m, "")
			b := escapedSSA(t, f, st.Schedule(a.Path))
			c := escapedSSA(t, m, st.Schedule(b.Path))
			if a.Cause != b.Cause || c.Cause != b.Cause || !slices.Equal(a.Path, b.Path) || !slices.Equal(c.Path, b.Path) {
				t.Fatalf("%v: %#v %#v %#v", n, a, b, c)
			}
		}
	}
}
