package schedtest

import (
	"errors"
	"testing"
)

func TestScriptEnd(t *testing.T) {
	m := Machine[ModelState]{
		model:  &program{entryLabels: []string{"writer"}},
		Actors: 1,
		Offer: func(s ModelState, i int) (string, int) {
			if s == 0 {
				return "write", 1
			}
			return "", 0
		},
		Resume:   func(s ModelState, c Choice) ModelState { return 1 },
		Terminal: func(s ModelState) error { return Deadlock(0) },
	}
	var script Script
	script.Run("writer")
	if _, err := script.execute(m, true); !errors.Is(err, Deadlock(0)) {
		t.Fatal(err)
	}
	m.Terminal = nil
	m.Eventually = func(s ModelState) bool { return false }
	if _, err := script.execute(m, true); !errors.Is(err, ProgressError{-1}) {
		t.Fatal(err)
	}
	m.Resume = func(s ModelState, c Choice) ModelState { return 0 }
	var cycle Script
	cycle.Through("writer", "write")
	if _, err := cycle.execute(m, true); !errors.Is(err, ProgressError{0}) {
		t.Fatal(err)
	}
}
