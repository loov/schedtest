package progress

import (
	"testing"

	"github.com/loov/schedtest"
)

// The named choice in modeltest.scripted assigns a new array before
// slicing it. Both choices must preserve the order after that assignment.
func arrayOptions(s *schedtest.Scenario) {
	var picked string
	s.Go("worker", func(a *schedtest.Actor) {
		names := [2]string{"keep", "drop"}
		if a.ChooseNamed("order", []string{"direct", "reverse"}) != 0 {
			names = [2]string{"drop", "keep"}
		}
		n := a.ChooseNamed("action", names[:])
		picked = names[n]
	})
	s.Predicate("dropped", func() bool { return picked == "drop" })
}

// A held slice still points at the destination after the whole array
// is copied. A later write through the source cannot change the copy.
func copyOptions(s *schedtest.Scenario) {
	s.Go("worker", func(a *schedtest.Actor) {
		var names [2]string
		alias := names[:]
		src := [2]string{"keep", "drop"}
		names = src
		src[1] = "changed"
		a.Step("pause")
		if src[1] != "changed" || alias[1] != "drop" {
			panic("aliased copy")
		}
		a.ChooseNamed("action", alias)
	})
}

// The second assignment must use the value loaded before the pause,
// including when the first assignment changes the original array.
func arrayAcrossPause(s *schedtest.Scenario) {
	s.Go("worker", func(a *schedtest.Actor) {
		var src, dst [2]int
		src[0] = a.Choose("value", 2)
		src[0], dst, _ = 7, src, a.Step("pause")
		if src[0] != 7 || dst[0] == 7 {
			panic("late array load")
		}
		if dst[0] == 1 {
			a.Step("one")
		}
	})
}

func sharedArrayDestination(s *schedtest.Scenario) {
	var names [2]string
	s.Go("worker", func(a *schedtest.Actor) {
		names = [2]string{"keep", "drop"}
		a.ChooseNamed("action", names[:])
	})
}

func sharedArraySource(s *schedtest.Scenario) {
	var names [2]string
	s.Go("worker", func(a *schedtest.Actor) {
		copied := names
		a.ChooseNamed("action", copied[:])
	})
}

func checkArrayOptions(t *testing.T, cfg schedtest.ModelConfig) {
	t.Helper()
	m, err := cfg.Compile(arrayOptions)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ order, want string }{
		{"direct", "0,0,0.1"},
		{"reverse", "0,0.1,0"},
	} {
		var script schedtest.Script
		script.Choose("worker", "order", tc.order)
		script.Choose("worker", "action", "drop")
		script.Expect("dropped")
		if path, err := script.Resolve(m); err != nil || schedtest.Schedule(path) != tc.want {
			t.Fatal(tc, path, err)
		}
	}
	copied, err := cfg.Compile(copyOptions)
	if err != nil {
		t.Fatal(err)
	}
	var script schedtest.Script
	script.Choose("worker", "action", "drop")
	if path, err := script.Resolve(copied); err != nil || schedtest.Schedule(path) != "0,0,0.1" {
		t.Fatal(path, err)
	}
}
