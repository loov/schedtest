package modeltest

import (
	"errors"
	"slices"
	"testing"

	st "github.com/loov/schedtest"
)

func checkCompiled(t *testing.T) {
	for _, n := range []int{1, 2, 1} {
		m, err := machineSSA(n)
		if err != nil {
			t.Fatal(n, err)
		}
		_, err = m.Explore(st.Options{Schedule: "0,0,1,2,2"})
		var f *st.Failure
		var p st.ModelPanic
		if !errors.As(err, &f) || !errors.As(f.Cause, &p) || len(f.Path) != 5 {
			t.Fatal(n, err)
		}
		if len(f.Events) != 5 || !slices.Equal(f.Events[4].Causes, []int{4}) || len(f.WaitFor) != 2-n {
			t.Fatal(n, f.Events, f.WaitFor)
		}
		if n == 1 {
			if edge := f.WaitFor[0]; edge.Actor != 1 || edge.Operation != "send" || edge.Reason != "buffer holds 1 of 1 values" {
				t.Fatal(edge)
			}
		}
		s := m.Initial
		for _, c := range f.Path[:3] {
			s = m.Resume(s, c)
		}
		if _, choices := m.Offer(s, 1); choices != n-1 {
			t.Fatal(n, choices)
		}
	}
}
