package modeltest

import (
	"errors"
	"runtime"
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
	path := script.Check(t, m)
	if steps != 2 || len(path) != 2 {
		t.Fatal(steps, path)
	}
	published, ok := schedtest.LookupPredicate(m, "published")
	if !ok || published(m.Initial) {
		t.Fatal("expected an initially false predicate")
	}
	paused := resume(m.Initial, path[0])
	done := resume(paused, path[1])
	if published(done) || !published(paused) || published(m.Initial) || steps != 2 {
		t.Fatal("predicate did not read the requested state")
	}
	if missing, ok := schedtest.LookupPredicate(m, "missing"); ok || missing != nil {
		t.Fatal("found missing predicate")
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
	setup := func(s *schedtest.Scenario) {
		s.Go("write", func(a *schedtest.Actor) {
			a.Step("write")
			a.ChooseNamed("write", []string{"slow", "fast"})
		})
		s.Go("empty", func(*schedtest.Actor) {})
	}
	for _, tc := range []struct {
		name string
		mode schedtest.ModelMode
	}{
		{"default", schedtest.ModelOptimized},
		{"reference", schedtest.ModelReference},
		{"compare", schedtest.ModelCompare},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, err := (schedtest.ModelConfig{Mode: tc.mode}).Compile(setup)
			if err != nil {
				t.Fatal(err)
			}
			var through, choose, empty schedtest.Script
			through.Through("write", "write")
			choose.Choose("write", "write", "fast")
			empty.Through("empty", "empty")
			if path, err := through.Resolve(m); err != nil || len(path) != 2 {
				t.Fatal(path, err)
			}
			if path, err := choose.Resolve(m); err != nil || schedtest.Schedule(path) != "0,0,0.1" {
				t.Fatal(path, err)
			}
			if _, err := empty.Resolve(m); err == nil {
				t.Fatal("matched entry")
			}
		})
	}
}

func firstChild()  {}
func secondChild() {}

type alarm struct{}

func (*alarm) expire()      {}
func genericChild[T any](T) {}

func TestScriptDynamicActors(t *testing.T) {
	for _, repeated := range []bool{false, true} {
		m, err := schedtest.CompileCase(repeated, func(s *schedtest.Scenario, same bool) {
			s.Go("start", func(*schedtest.Actor) {
				go firstChild()
				if same {
					go firstChild()
				} else {
					go secondChild()
				}
				time.AfterFunc(time.Second, firstChild)
				if same {
					time.AfterFunc(time.Second, firstChild)
				} else {
					time.AfterFunc(time.Second, secondChild)
				}
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		if id, err := m.ActorID("start"); err != nil || id != 0 {
			t.Fatal(id, err)
		}
		if _, err := m.ActorID("missing"); err == nil {
			t.Fatal("found missing actor")
		}
		for _, kind := range []string{"go", "timer"} {
			var s schedtest.Script
			s.Run("start")
			if kind == "timer" {
				s.Advance(time.Second)
			}
			bad, second, first := kind, kind+":secondChild", kind+":firstChild"
			if repeated {
				bad, second, first = first, first+"[1]", first+"[0]"
			}
			ambiguous := s
			ambiguous.Run(bad)
			if _, err := ambiguous.Resolve(m); err == nil || !strings.Contains(err.Error(), "ambiguous") {
				t.Fatal(bad, err)
			}
			s.Run(second)
			s.Run(first)
			path, err := s.Resolve(m)
			if err != nil || len(path) < 3 || path[len(path)-2].Actor <= path[len(path)-1].Actor {
				t.Fatal(second, path, err)
			}
		}
	}
}

func TestScriptSourceNames(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		go firstChild()
		go secondChild()
		s.Go("start", func(*schedtest.Actor) {
			go genericChild(1)
			time.AfterFunc(0, new(alarm).expire)
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	var s schedtest.Script
	s.Run("go:secondChild")
	s.Run("go")
	s.Run("start")
	s.Run("go:genericChild")
	s.Run("timer:expire")
	if _, err := s.Resolve(m); err != nil {
		t.Fatal(err)
	}
}

func gateChild() { runtime.Gosched(); runtime.Gosched() }

func TestScriptBuiltinLabel(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("start", func(*schedtest.Actor) {
			go close(make(chan int))
			go gateChild()
			go gateChild()
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	var s schedtest.Script
	s.Run("start")
	s.Through("go:gateChild[0]", "yield")
	s.Run("go:gateChild[0]")
	path, err := s.Resolve(m)
	if err != nil || len(path) < 2 || path[len(path)-1].Actor != path[len(path)-2].Actor || path[len(path)-2].Label != "yield" || path[len(path)-1].Label != "yield" {
		t.Fatal(path, err)
	}
}

func waitChild(ch chan int) { <-ch }
func TestScriptBlockedInstance(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("start", func(*schedtest.Actor) { ch := make(chan int); go waitChild(ch); go waitChild(ch) })
	})
	if err != nil {
		t.Fatal(err)
	}
	var s schedtest.Script
	s.Run("start")
	s.Run("go:waitChild[0]")
	blocked := s
	blocked.Run("go:waitChild[0]")
	if _, err := blocked.Resolve(m); err == nil || !strings.Contains(err.Error(), "blocked") {
		t.Fatal(err)
	}
	s.Run("go:waitChild[1]")
	if _, err := s.Resolve(m); err != nil {
		t.Fatal(err)
	}
}

func chainTimer() { time.AfterFunc(0, secondChild) }

func TestScriptTimerReuse(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("start", func(*schedtest.Actor) { time.AfterFunc(0, chainTimer) })
	})
	if err != nil {
		t.Fatal(err)
	}
	var s schedtest.Script
	s.Run("start")
	s.Run("timer:chainTimer")
	s.Run("timer:secondChild")
	path, err := s.Resolve(m)
	if err != nil || len(path) != 3 || path[1].Actor != path[2].Actor {
		t.Fatal(path, err)
	}
	var through schedtest.Script
	through.Run("start")
	through.Through("timer:chainTimer", "timer")
	if path, err := through.Resolve(m); err == nil || len(path) != 2 {
		t.Fatal(path, err)
	}
}

func TestScriptInitialPredicate(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		n := 0
		s.Predicate("initial", func() bool { return n == 0 })
		s.Go("writer", func(*schedtest.Actor) { n++ })
	})
	if err != nil {
		t.Fatal(err)
	}
	var script schedtest.Script
	script.Expect("initial")
	path := script.Check(t, m)
	stats, err := m.Explore(schedtest.Options{Schedule: schedtest.Schedule(path)})
	if err != nil || stats.Steps != 0 || !stats.Replayed || stats.Complete {
		t.Fatal(stats, err)
	}
	script.Run("writer")
	script.Expect("initial")
	path, err = script.Resolve(m)
	if err == nil {
		t.Fatal("expected failure")
	}
	for _, want := range []string{"script command 3", "last step: 1. 0:writer/0", "Run(\"writer\")", "Expect(\"initial\")", "n=0→1", "-schedtest.replay=" + schedtest.Schedule(path)} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("missing %q: %v", want, err)
		}
	}
}

func TestScriptNativeFailure(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		n := 0
		s.Invariant(func() bool { return n == 0 })
		s.Go("writer", func(*schedtest.Actor) { n++ })
	})
	if err != nil {
		t.Fatal(err)
	}
	var s schedtest.Script
	s.Run("writer")
	_, err = s.Resolve(m)
	f, ok := errors.AsType[*schedtest.Failure](err)
	if !ok {
		t.Fatal(err)
	}
	if _, ok := f.Cause.(schedtest.Violation); !ok {
		t.Fatal(f)
	}
	if replay, err := m.ReplayNative(t, f); err != nil || !replay.Reproduced {
		t.Fatal(replay, err)
	}
}

func TestScriptGeneratedPredicate(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Predicate("done", func() bool { return false })
		s.Go("writer", func(*schedtest.Actor) {})
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, initial := range []bool{true, false} {
		var s schedtest.Script
		if !initial {
			s.Run("writer")
		}
		s.Expect("done")
		_, err := s.Resolve(m)
		f, ok := errors.AsType[*schedtest.Failure](err)
		if !ok {
			t.Fatal(err)
		}
		var b strings.Builder
		if err := (schedtest.ModelConfig{}).WriteScenario(&b, "demo", "TestSaved", "setup", f); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(b.String(), `script.Expect("done")`) || !strings.Contains(b.String(), "script.Resolve(m)") || strings.Contains(b.String(), `script.Run("writer")`) == initial {
			t.Fatal(b.String())
		}
	}
}

func TestScriptBuiltinEntry(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("go builtin", func(a *schedtest.Actor) { a.Step("next") })
	})
	if err != nil {
		t.Fatal(err)
	}
	var script schedtest.Script
	script.Run("go builtin")
	if path, err := script.Resolve(m); err != nil || len(path) != 2 || path[1].Label != "next" {
		t.Fatal(path, err)
	}
}

func TestScriptMethodExpression(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		go (*alarm).expire(new(alarm))
		go new(alarm).expire()
		f := new(alarm).expire
		go f()
	})
	if err != nil {
		t.Fatal(err)
	}
	var ambiguous schedtest.Script
	ambiguous.Run("go:expire")
	if _, err := ambiguous.Resolve(m); err == nil || !strings.Contains(err.Error(), "ambiguous") {
		t.Fatal(err)
	}
	for i, name := range []string{"go:expire[0]", "go:expire[1]", "go:expire[2]"} {
		var script schedtest.Script
		script.Run(name)
		path, err := script.Resolve(m)
		if err != nil || len(path) != 1 || path[0].Actor != i {
			t.Fatal(name, path, err)
		}
	}
}

// A script that names a callback due now may need to dispatch it first.
// The dispatch counts as a step and must survive replay.
func TestScriptImmediateTimer(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		x := time.AfterFunc(0, firstChild)
		y := time.AfterFunc(0, secondChild)
		a := time.AfterFunc(0, new(alarm).expire)
		a.Stop()
		s.Go("stop", func(*schedtest.Actor) {
			if x.Stop() || y.Stop() {
				panic("stopped dispatched callback")
			}
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	var s schedtest.Script
	ambiguous := s
	ambiguous.Run("timer")
	if _, err := ambiguous.Resolve(m); err == nil || !strings.Contains(err.Error(), "ambiguous") {
		t.Fatal(err)
	}
	s.Run("timer:secondChild")
	s.Run("timer")
	s.Run("stop")
	path, err := s.Resolve(m)
	if err != nil {
		t.Fatal(err)
	}
	m.Search(t, schedtest.Options{Schedule: schedtest.Schedule(path)})
}

func TestGroupEntryLabels(t *testing.T) {
	setup := func(s *schedtest.Scenario) {
		s.Go("before", func(*schedtest.Actor) {})
		s.Group("worker", 2, func(a *schedtest.Actor) { a.Step("worker") })
		s.Group("", 1, func(*schedtest.Actor) {})
	}
	for _, cfg := range []schedtest.ModelConfig{{}, {SharedMemory: true}, {Mode: schedtest.ModelReference}, {Mode: schedtest.ModelCompare}} {
		m, err := cfg.Compile(setup)
		if err != nil {
			t.Fatal(err)
		}
		for id, want := range []string{"before", "worker[0]", "worker[1]", "[0]"} {
			if label, n := m.Offer(m.Initial, id); label != want || n != 1 {
				t.Fatal(id, label, n, want)
			}
		}
		next := m.Resume(m.Initial, schedtest.Choice{Actor: 2})
		if label, n := m.Offer(next, 2); label != "worker" || n != 1 {
			t.Fatal(label, n)
		}
	}
}

func TestScriptBranches(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("reader", func(*schedtest.Actor) {})
		s.Go("writer", func(*schedtest.Actor) {})
		s.Predicate("ready", func() bool { return true })
	})
	if err != nil {
		t.Fatal(err)
	}
	var prefix schedtest.Script
	for range 10 {
		prefix.Expect("ready")
		read, write := prefix, prefix
		read.Run("reader")
		write.Run("writer")
		for id, branch := range []schedtest.Script{read, write} {
			path, err := branch.Resolve(m)
			if err != nil || len(path) != 1 || path[0].Actor != id {
				t.Fatalf("branch %d: got %v, %v", id, path, err)
			}
		}
	}
}
