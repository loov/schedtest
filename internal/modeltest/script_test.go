package modeltest

import (
	"strings"
	"testing"
	"time"

	"github.com/loov/schedtest"
)

func scripted(s *schedtest.Scenario, reversed bool) {
	if reversed {
		s.Go("other", func(*schedtest.Actor) {})
	}
	s.Group("worker", 2, func(a *schedtest.Actor) {
		a.Step("ready")
		names := [2]string{"keep", "drop"}
		if reversed {
			names = [2]string{"drop", "keep"}
		}
		n := a.ChooseNamed("action", names[:])
		if names[n] != "drop" {
			panic("wrong action")
		}
		go func() { time.AfterFunc(time.Second, func() {}) }()
	})
	if !reversed {
		s.Go("other", func(*schedtest.Actor) {})
	}
}

func TestNamedScript(t *testing.T) {
	var script schedtest.Script
	script.Through("worker[1]", "ready")
	script.Choose("worker[1]", "action", "drop")
	script.Run("go")
	script.Advance(time.Second)
	script.Run("timer")
	for _, reverse := range []bool{false, true} {
		m, err := schedtest.CompileCase(reverse, scripted)
		if err != nil {
			t.Fatal(err)
		}
		path, err := script.Resolve(m)
		if err != nil {
			t.Fatal(err)
		}
		want := "1,1,1.1,3,@1s,11"
		if reverse {
			want = "2,2,2,3,@1s,11"
		}
		if schedtest.Schedule(path) != want {
			t.Fatal(path)
		}
		m.Search(t, schedtest.Options{Schedule: schedtest.Schedule(path)})
	}
}

func TestInvalidScript(t *testing.T) {
	m, err := schedtest.CompileCase(false, scripted)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		why string
		run func(*schedtest.Script)
	}{
		{"unknown", func(s *schedtest.Script) { s.Run("missing") }},
		{"unavailable", func(s *schedtest.Script) { s.Advance(time.Second) }},
		{"blocked", func(s *schedtest.Script) { s.Through("other", "absent") }},
		{"choice", func(s *schedtest.Script) { s.Run("worker[0]") }},
		{"missing", func(s *schedtest.Script) { s.Choose("worker[0]", "action", "missing") }},
	} {
		var script schedtest.Script
		tc.run(&script)
		if _, err := script.Resolve(m); err == nil || !strings.Contains(err.Error(), tc.why) {
			t.Errorf("want %q, got %v", tc.why, err)
		}
	}
}

func TestScriptReportsFailure(t *testing.T) {
	m, err := schedtest.CompileCase(false, scripted)
	if err != nil {
		t.Fatal(err)
	}
	var script schedtest.Script
	script.Choose("worker[0]", "action", "keep")
	path, err := script.Resolve(m)
	if err == nil || !strings.Contains(err.Error(), "wrong action") || !strings.Contains(err.Error(), "-schedtest.replay="+schedtest.Schedule(path)) {
		t.Fatal(path, err)
	}
}

func TestAmbiguousNames(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("duplicate", func(*schedtest.Actor) {})
		s.Go("duplicate", func(*schedtest.Actor) {})
		s.Go("actor", func(a *schedtest.Actor) { a.ChooseNamed("option", []string{"x", "x"}) })
	})
	if err != nil {
		t.Fatal(err)
	}
	var actor, option schedtest.Script
	actor.Run("duplicate")
	option.Choose("actor", "option", "x")
	for _, script := range []schedtest.Script{actor, option} {
		if _, err := script.Resolve(m); err == nil || !strings.Contains(err.Error(), "ambiguous") {
			t.Fatal(err)
		}
	}
}

func TestScriptPredicates(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		n := 0
		s.Predicate("published", func() bool { return n == 1 })
		s.Predicate("finished", func() bool { return n == 2 })
		s.Go("writer", func(a *schedtest.Actor) { n++; a.Step("pause"); n++ })
		s.Eventually(func() bool { return n == 2 })
	})
	if err != nil {
		t.Fatal(err)
	}
	var script schedtest.Script
	script.Until("writer", "published")
	script.Expect("published")
	script.Run("writer")
	script.Expect("finished")
	steps := 0
	resume := m.Resume
	m.Resume = func(s schedtest.ModelState, c schedtest.Choice) schedtest.ModelState { steps++; return resume(s, c) }
	if path := script.Check(t, m); steps != 2 || len(path) != 2 {
		t.Fatal(steps, path)
	}
	for _, tc := range []struct {
		why string
		run func(*schedtest.Script)
	}{
		{"unknown predicate", func(s *schedtest.Script) { s.Expect("missing") }},
		{"expected", func(s *schedtest.Script) { s.Expect("finished") }},
		{"already true", func(s *schedtest.Script) { s.Until("writer", "published"); s.Until("writer", "published") }},
		{"blocked", func(s *schedtest.Script) { s.Run("writer"); s.Until("writer", "published") }},
	} {
		var script schedtest.Script
		tc.run(&script)
		if _, err := script.Resolve(m); err == nil || !strings.Contains(err.Error(), tc.why) {
			t.Errorf("want %q, got %v", tc.why, err)
		}
	}
}

func TestScriptRejectsInvalidPredicates(t *testing.T) {
	_, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Predicate("done", func() bool { return true })
		s.Predicate("done", func() bool { return false })
		s.Go("actor", func(*schedtest.Actor) {})
	})
	if err == nil || !strings.Contains(err.Error(), "duplicate predicate") {
		t.Fatal(err)
	}
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		n := 0
		s.Predicate("increment", func() bool { n++; return true })
		s.Go("actor", func(*schedtest.Actor) {})
	})
	if err != nil {
		t.Fatal(err)
	}
	var script schedtest.Script
	script.Expect("increment")
	if _, err := script.Resolve(m); err == nil || !strings.Contains(err.Error(), "changed shared state") {
		t.Fatal(err)
	}
}

func TestScriptEntryLabel(t *testing.T) {
	for _, mode := range []schedtest.ModelMode{schedtest.ModelOptimized, schedtest.ModelReference, schedtest.ModelCompare} {
		m, err := (schedtest.ModelConfig{Mode: mode}).Compile(func(s *schedtest.Scenario) {
			s.Go("write", func(a *schedtest.Actor) {
				a.Step("write")
				a.ChooseNamed("write", []string{"slow", "fast"})
			})
			s.Go("empty", func(*schedtest.Actor) {})
		})
		if err != nil {
			t.Fatal(err)
		}
		var through, choose, empty schedtest.Script
		through.Through("write", "write")
		choose.Choose("write", "write", "fast")
		empty.Through("empty", "empty")
		if path, err := through.Resolve(m); err != nil || len(path) != 2 {
			t.Fatal(mode, path, err)
		}
		if path, err := choose.Resolve(m); err != nil || schedtest.Schedule(path) != "0,0,0.1" {
			t.Fatal(mode, path, err)
		}
		if _, err := empty.Resolve(m); err == nil {
			t.Fatalf("mode %d matched entry", mode)
		}
	}
}
