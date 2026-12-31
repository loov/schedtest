package schedtest

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/loov/schedtest/internal/search"
)

// TestScriptEnd checks that Check reports a deadlock at the end of the
// script and an Eventually condition that never held, including on a cycle.
func TestScriptEnd(t *testing.T) {
	m := Compiled{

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
	testBindings(&m).Managed = &modelExecution{compiledProgram: new(compiledProgram), entryLabels: []string{"writer"}}
	var script Script
	script.Run("writer")
	if _, err := script.Execute(m, true); !errors.Is(err, Deadlock(0)) {
		t.Fatal(err)
	}
	m.Terminal = nil
	m.Eventually = func(s ModelState) bool { return false }
	if _, err := script.Execute(m, true); !errors.Is(err, ProgressError{CycleStart: -1}) {
		t.Fatal(err)
	}
	m.Resume = func(s ModelState, c Choice) ModelState { return 0 }
	var cycle Script
	cycle.Through("writer", "write")
	if _, err := cycle.Execute(m, true); !errors.Is(err, ProgressError{CycleStart: 0}) {
		t.Fatal(err)
	}
}

// TestScriptLimitsAndFairness checks MaxSteps and that a fair cycle still
// fails Eventually, and that invalid fairness options are rejected.
func TestScriptLimitsAndFairness(t *testing.T) {
	m := Compiled{
		Actors: 2,
		Offer: func(s ModelState, i int) (string, int) {
			if s > 1000 {
				return "", 0
			}
			return "step", 1
		},
		Resume: func(s ModelState, c Choice) ModelState { return s + 1 },
	}
	testBindings(&m).Managed = &modelExecution{compiledProgram: new(compiledProgram), entryLabels: []string{"work", "exit"}}
	var script Script
	script.Run("work")
	script.MaxSteps = -1
	if _, err := script.Resolve(m); err == nil || !strings.Contains(err.Error(), "MaxSteps") {
		t.Fatal(err)
	}
	script.MaxSteps = 0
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
		if _, err := s.Execute(m, true); err != nil {
			t.Fatal(err)
		}
	}

	// Both actors now run on the cycle, yet Eventually still fails.
	for _, s := range []Script{{WeakFair: true}, {FairActions: []Action{func(c Choice) bool { return c.Actor == 1 }}}} {
		s.Through("work", "step")
		s.Through("exit", "step")
		if _, err := s.Execute(m, true); !errors.Is(err, ProgressError{CycleStart: 0}) {
			t.Fatalf("fair cycle: %v", err)
		}
	}
	panics := Script{FairActions: []Action{func(Choice) bool { panic("fair") }}}
	panics.Through("work", "step")
	_, err := panics.Execute(m, true)
	f, ok := search.Find[*Failure](err)
	if !ok || !search.Has[*search.PanicFailure](err) {
		t.Fatal(err)
	}
	if err := (ModelConfig{}).WriteScenario(new(strings.Builder), "demo", "TestX", "setup", f); err == nil {
		t.Error("exported script without panicking fair action")
	}
	invalid := Script{FairActions: []Action{nil}}
	invalid.Through("work", "step")
	if _, err := invalid.Execute(m, true); err == nil || err.Error() != "schedtest: nil fair action" {
		t.Fatal(err)
	}
	m.Eventually = nil
	invalid.FairActions = nil
	invalid.WeakFair = true
	if _, err := invalid.Execute(m, true); err == nil || err.Error() != "schedtest: weak fairness requires Eventually or Responses" {
		t.Fatal(err)
	}
}

// TestScriptReplay checks that a script under -schedtest.replay accepts only
// a replay that matches its steps exactly.
func TestScriptReplay(t *testing.T) {
	previous := *search.ReplayFlag
	t.Cleanup(func() { *search.ReplayFlag = previous })
	m := Compiled{
		Actors: 1,
		Offer: func(s ModelState, i int) (string, int) {
			if s != 0 {
				return "", 0
			}
			return "step", 1
		},
		Resume: func(s ModelState, c Choice) ModelState { return 1 },
	}
	testBindings(&m).Managed = &modelExecution{compiledProgram: new(compiledProgram), entryLabels: []string{"writer"}}
	var script Script
	script.Run("writer")
	for _, raw := range []string{"invalid", "[]", "0,0", "1", "0.1", "@1s", "0"} {
		*search.ReplayFlag = raw
		if _, err := script.Execute(m, true); (err == nil) != (raw == "0") {
			t.Errorf("replay %q: %v", raw, err)
		}
	}
}

// TestScriptReplayClock checks that a replayed clock step must have the
// scripted delay.
func TestScriptReplayClock(t *testing.T) {
	previous := *search.ReplayFlag
	t.Cleanup(func() { *search.ReplayFlag = previous })
	m := Compiled{Delay: func(ModelState) time.Duration { return time.Second }, Resume: func(s ModelState, c Choice) ModelState { return s + 1 }}
	testBindings(&m).Managed = &modelExecution{compiledProgram: new(compiledProgram)}
	var script Script
	script.Advance(time.Second)
	for _, raw := range []string{"@1s", "@2s"} {
		*search.ReplayFlag = raw
		if _, err := script.Execute(m, true); (err == nil) != (raw == "@1s") {
			t.Errorf("replay %q: %v", raw, err)
		}
	}
}

// TestScriptFailureContext checks that a failure names the script command
// and the unfinished replay, and that an initial fault names no command.
func TestScriptFailureContext(t *testing.T) {
	previous := *search.ReplayFlag
	t.Cleanup(func() { *search.ReplayFlag = previous })
	m := Compiled{Actors: 1,
		Offer:  func(ModelState, int) (string, int) { return "work", 1 },
		Resume: func(s ModelState, c Choice) ModelState { return s + 1 },
	}
	testBindings(&m).Managed = &modelExecution{compiledProgram: new(compiledProgram), entryLabels: []string{"write"}}
	var script Script
	script.Through("write", "work")
	*search.ReplayFlag = "0,0"
	check := func(cause error) *Failure {
		t.Helper()
		m.Check = func(s ModelState) error { return cause }
		_, err := script.Execute(m, true)
		f, ok := errors.AsType[*Failure](err)
		if !ok || f.Cause != cause || !strings.Contains(err.Error(), "script command 1") || !strings.Contains(err.Error(), "executed 1 of 2") {
			t.Fatal(err)
		}
		return f
	}
	if search.FailureSignature(check(Fault("x")).Cause) == search.FailureSignature(check(errors.New("x")).Cause) {
		t.Fatal("different errors have identical signatures")
	}
	*search.ReplayFlag = ""
	m.Eventually = func(ModelState) bool { panic("initial fault") }
	_, err := script.Execute(m, true)
	if err == nil || !strings.Contains(err.Error(), "script initial state") || strings.Contains(err.Error(), "Through(") {
		t.Fatal(err)
	}
}

// TestScriptCommandErrors checks the messages for an actor that cannot run
// and an actor that offers several alternatives, and that Resolve stops at
// a failing check.
func TestScriptCommandErrors(t *testing.T) {
	variants := 1
	m := Compiled{
		Actors: 1,
		Offer: func(s ModelState, i int) (string, int) {
			if s != 0 {
				return "", 0
			}
			return "write", variants
		},
		Resume: func(s ModelState, c Choice) ModelState { return 1 },
	}
	testBindings(&m).Managed = &modelExecution{compiledProgram: new(compiledProgram), entryLabels: []string{"writer"}}
	var twice Script
	twice.Run("writer")
	twice.Run("writer")
	if _, err := twice.Resolve(m); err == nil || !strings.Contains(err.Error(), `"writer" blocked or returned before its first step`) {
		t.Fatal(err)
	}
	var once Script
	once.Run("writer")
	m.Check = func(s ModelState) error { return Violation("checked") }
	if _, err := once.Resolve(m); !errors.Is(err, Violation("checked")) {
		t.Fatal(err)
	}
	m.Check = nil
	variants = 2
	if _, err := once.Resolve(m); err == nil || !strings.Contains(err.Error(), `"writer" requires a choice at "write"`) {
		t.Fatal(err)
	}
}

func testBindings(m *Compiled) *search.Bindings[ModelState] {
	return search.TestingBindings((*modelMachine)(m))
}
