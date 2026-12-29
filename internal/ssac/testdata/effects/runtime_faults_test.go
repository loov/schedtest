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

func runtimeMakeSlice(s *st.Scenario) {
	s.Go("make", func(a *st.Actor) {
		defer func() { recover() }()
		_ = make([]int, a.Choose("n", 3), 1)
	})
}

func runtimePointer(s *st.Scenario) {
	s.Go("nil", func(a *st.Actor) {
		defer func() { recover() }()
		q := []int{1}
		p := &q[0]
		if a.Choose("pick", 2) == 1 {
			p = nil
		}
		*p = 4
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

func runtimePointerRead(s *st.Scenario) {
	s.Go("read", func(a *st.Actor) {
		defer func() { recover() }()
		q := []int{1}
		p := &q[0]
		if a.Choose("pick", 2) == 1 {
			p = nil
		}
		a.Step("ready")
		_ = *p
	})
}

func runtimePointerEntry(s *st.Scenario) {
	s.Go("load", func(a *st.Actor) {
		defer func() { recover() }()
		var links [2]*int
		var cell int
		links[1] = &cell
		p := links[a.Choose("pick", 2)]
		a.Step("ready")
		_ = *p
	})
}

func runtimeMakeNegative(s *st.Scenario) {
	s.Go("negative", func(a *st.Actor) {
		defer func() { recover() }()
		n := a.Choose("n", 2) - 1
		_ = make([]int, n, 3)
	})
}

func TestCompiledRecoverRuntimeFaults(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(*st.Scenario)
		runs  int
	}{
		{"shift", runtimeShift, 2},
		{"shift-helper", runtimeShiftHelper, 2},
		{"pointer-read", runtimePointerRead, 2},
		{"pointer-entry", runtimePointerEntry, 2},
		{"negative", runtimeMakeNegative, 2},
		{"make", runtimeMakeSlice, 3},
		{"pointer", runtimePointer, 2},
	} {
		t.Run(tc.name, func(t *testing.T) { compareNativeTraces(t, tc.setup, tc.runs) })
	}
}
