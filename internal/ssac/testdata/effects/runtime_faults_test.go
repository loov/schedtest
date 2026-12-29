package effects

import (
	"testing"

	st "github.com/loov/schedtest"
)

func runtimeShift(s *st.Scenario) {
	s.Go("shift", func(a *st.Actor) {
		defer func() { recover() }()
		n := a.Choose("n", 2) - 1
		_ = 1 << n
	})
}

func runtimeShiftHelper(s *st.Scenario) {
	s.Go("shift", func(a *st.Actor) {
		n := int16(a.Choose("n", 2) - 1)
		if caughtShift(n) != (n < 0) {
			a.Fatal("wrong recovery result")
		}
	})
}

func caughtShift[T ~int16](n T) (caught bool) {
	defer func() { caught = recover() != nil }()
	_ = 1 >> n
	return false
}

func TestCompiledRecoverRuntimeFaults(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(*st.Scenario)
		runs  int
	}{
		{"shift", runtimeShift, 2},
		{"shift-helper", runtimeShiftHelper, 2},
	} {
		t.Run(tc.name, func(t *testing.T) { compareNativeTraces(t, tc.setup, tc.runs) })
	}
}
