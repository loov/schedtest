package effects

import (
	"testing"

	st "github.com/loov/schedtest"
)

func runtimeDivide(s *st.Scenario) {
	s.Go("divide", func(a *st.Actor) {
		_ = 1 / a.Choose("divisor", 2)
	})
}

func TestCompiledRuntimeFaultReplay(t *testing.T) {
	m, err := st.Compile(runtimeDivide)
	if err != nil {
		t.Fatal(err)
	}
	_, failure := m.Explore(st.Options{})
	if failure == nil {
		t.Fatal("expected a runtime fault")
	}
	got, err := m.ReplayNative(t, failure)
	if err != nil || !got.Reproduced {
		t.Fatal(got, err)
	}
}
