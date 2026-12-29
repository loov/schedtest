package modeltest

import (
	"errors"
	"testing"

	st "github.com/loov/schedtest"
)

func checkCompiled(t *testing.T) {
	for target := 0; target <= 3; target++ {
		m, err := machineSSA(target)
		if err != nil {
			t.Fatal(err)
		}
		_, err = m.Explore(st.Options{})
		if target <= 2 {
			if err != nil {
				t.Fatal(target, err)
			}
			continue
		}
		f, ok := errors.AsType[*st.Failure](err)
		if !ok {
			t.Fatal(target, err)
		}
		_, err = m.Explore(st.Options{Schedule: st.Schedule(f.Path)})
		if p, ok := errors.AsType[st.ProgressError](err); !ok || p.CycleStart != -1 {
			t.Fatal(target, err)
		}
	}
}
