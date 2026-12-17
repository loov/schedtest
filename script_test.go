package schedtest

import (
	"errors"
	"strings"
	"testing"
	"time"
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

func TestScriptLimitsAndFairness(t *testing.T) {
	m := Machine[ModelState]{
		model: &program{entryLabels: []string{"work", "exit"}}, Actors: 2,
		Offer: func(s ModelState, i int) (string, int) {
			if s > 1000 {
				return "", 0
			}
			return "step", 1
		},
		Resume: func(s ModelState, c Choice) ModelState { return s + 1 },
	}
	var script Script
	script.Run("work")
	if path, err := script.Resolve(m); err == nil || len(path) != 1000 {
		t.Fatal(len(path), err)
	}
	script.MaxSteps = 1001
	if path, err := script.Resolve(m); err != nil || len(path) != 1001 {
		t.Fatal(len(path), err)
	}
	m.Eventually = func(s ModelState) bool { return false }
	m.Resume = func(s ModelState, c Choice) ModelState { return s }
	for _, s := range []Script{{WeakFair: true}, {FairActions: []Action{func(c Choice) bool { return c.Actor == 1 }}}} {
		s.Through("work", "step")
		if _, err := s.execute(m, true); err != nil {
			t.Fatal(err)
		}
	}

	// Both actors now run on the cycle, yet Eventually still fails.
	for _, s := range []Script{{WeakFair: true}, {FairActions: []Action{func(c Choice) bool { return c.Actor == 1 }}}} {
		s.Through("work", "step")
		s.Through("exit", "step")
		if _, err := s.execute(m, true); !errors.Is(err, ProgressError{0}) {
			t.Fatalf("fair cycle: %v", err)
		}
	}
	invalid := Script{FairActions: []Action{nil}}
	invalid.Through("work", "step")
	if _, err := invalid.execute(m, true); err == nil || err.Error() != "schedtest: nil fair action" {
		t.Fatal(err)
	}
	m.Eventually = nil
	invalid.FairActions = nil
	invalid.WeakFair = true
	if _, err := invalid.execute(m, true); err == nil || err.Error() != "schedtest: weak fairness requires Eventually" {
		t.Fatal(err)
	}
}

func TestScriptReplay(t *testing.T) {
	previous := *replayFlag
	t.Cleanup(func() { *replayFlag = previous })
	m := Machine[ModelState]{
		model: &program{entryLabels: []string{"writer"}}, Actors: 1,
		Offer: func(s ModelState, i int) (string, int) {
			if s != 0 {
				return "", 0
			}
			return "step", 1
		},
		Resume: func(s ModelState, c Choice) ModelState { return 1 },
	}
	var script Script
	script.Run("writer")
	for _, raw := range []string{"invalid", "[]", "0,0", "1", "0.1", "@1s", "0"} {
		*replayFlag = raw
		if _, err := script.execute(m, true); (err == nil) != (raw == "0") {
			t.Errorf("replay %q: %v", raw, err)
		}
	}
}

func TestScriptReplayClock(t *testing.T) {
	previous := *replayFlag
	t.Cleanup(func() { *replayFlag = previous })
	m := Machine[ModelState]{model: &program{}, Delay: func(ModelState) time.Duration { return time.Second }, Resume: func(s ModelState, c Choice) ModelState { return s + 1 }}
	var script Script
	script.Advance(time.Second)
	for _, raw := range []string{"@1s", "@2s"} {
		*replayFlag = raw
		if _, err := script.execute(m, true); (err == nil) != (raw == "@1s") {
			t.Errorf("replay %q: %v", raw, err)
		}
	}
}

func TestScriptFailureContext(t *testing.T) {
	previous := *replayFlag
	t.Cleanup(func() { *replayFlag = previous })
	m := Machine[ModelState]{model: &program{entryLabels: []string{"write"}}, Actors: 1,
		Offer:  func(ModelState, int) (string, int) { return "work", 1 },
		Resume: func(s ModelState, c Choice) ModelState { return s + 1 },
	}
	var script Script
	script.Through("write", "work")
	*replayFlag = "0,0"
	check := func(cause error) *Failure {
		t.Helper()
		m.Check = func(s ModelState) error { return cause }
		_, err := script.execute(m, true)
		f, ok := errors.AsType[*Failure](err)
		if !ok || f.Cause != cause || !strings.Contains(err.Error(), "script command 1") || !strings.Contains(err.Error(), "executed 1 of 2") {
			t.Fatal(err)
		}
		return f
	}
	if failureSignature(check(Fault("x")).Cause) == failureSignature(check(errors.New("x")).Cause) {
		t.Fatal("different errors have identical signatures")
	}
	*replayFlag = ""
	m.Eventually = func(ModelState) bool { panic("initial fault") }
	_, err := script.execute(m, true)
	if err == nil || !strings.Contains(err.Error(), "script initial state") || strings.Contains(err.Error(), "Through(") {
		t.Fatal(err)
	}
}
