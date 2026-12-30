package schedtest

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func overlayExample(s *Scenario, want int) {
	s.Go("actor", func(a *Actor) {
		if want != 41 {
			a.Fatal("changed result")
		}
	})
}

func TestSourceMutation(t *testing.T) {
	search := func(cfg ModelConfig) (Stats, error) {
		m, err := CompileCaseWithConfig(cfg, 41, overlayExample)
		if err != nil {
			return Stats{}, err
		}
		return m.Explore(Options{})
	}
	change := changedResult()
	for range 2 {
		if _, err := search(ModelConfig{}); err != nil {
			t.Fatal(err)
		}
		r, err := change.Run(search)
		if err != nil || r.Failure == nil || !strings.Contains(r.Failure.Cause.Error(), "changed result") {
			t.Fatalf("%+v %v", r, err)
		}
	}
	if _, err := search(missingOverlay()); err == nil || !strings.Contains(err.Error(), "missing.go") {
		t.Fatalf("missing overlay file: %v", err)
	}
	change.Before = "want"
	if _, err := change.Run(search); err == nil {
		t.Fatal("ambiguous edit")
	}
}

// TestSourceMutationApply checks that Apply accepts exactly one distinct
// occurrence, counting overlapping matches.
func TestSourceMutationApply(t *testing.T) {
	file := filepath.Join(t.TempDir(), "x.go")
	if err := os.WriteFile(file, []byte("v := aaa\n"), 0o666); err != nil {
		t.Fatal(err)
	}
	for _, m := range []SourceMutation{
		{file, "", "b"},
		{file, "v", "v"},
		{file, "aa", "b"},
		{file, "c", "d"},
	} {
		if src, err := m.Apply(); err == nil {
			t.Errorf("%q -> %q: accepted, got %q", m.Before, m.After, src)
		}
	}
	src, err := SourceMutation{file, "aaa", "b"}.Apply()
	if err != nil || string(src) != "v := b\n" {
		t.Fatal(string(src), err)
	}
}

// TestSourceMutationStepLimit keeps an exceeded step limit from counting
// as a detected mutation.
func TestSourceMutationStepLimit(t *testing.T) {
	change := changedResult()
	_, err := change.Run(func(ModelConfig) (Stats, error) {
		return Stats{}, &Failure{Cause: errors.New("path longer than 5 steps")}
	})
	if err == nil {
		t.Fatal("step limit counted as detection")
	}
}

func mutationDepth(n int) int {
	if n == 0 {
		return 0
	}
	return mutationDepth(n-1) + 1
}

func limitExample(s *Scenario, n int) {
	s.Go("actor", func(a *Actor) {
		if mutationDepth(n) != n {
			a.Fatal("bad depth")
		}
	})
}

// TestSourceMutationLimitation keeps a mutation that only exceeds the
// model's call depth from counting as detected.
func TestSourceMutationLimitation(t *testing.T) {
	search := func(cfg ModelConfig) (Stats, error) {
		m, err := CompileCaseWithConfig(cfg, 10, limitExample)
		if err != nil {
			return Stats{}, err
		}
		return m.Explore(Options{})
	}
	if _, err := search(ModelConfig{}); err != nil {
		t.Fatal(err)
	}
	change := deeperRecursion()
	r, err := change.Run(search)
	if r.Failure != nil || !errors.As(err, new(Limitation)) {
		t.Fatalf("%+v %v", r, err)
	}
}

// TestSourceMutationScript counts an unmet script expectation as
// detection and returns a script mistake, such as an unknown predicate,
// as an error.
func TestSourceMutationScript(t *testing.T) {
	m := Machine[ModelState]{
		model: &modelExecution{compiledProgram: new(compiledProgram), entryLabels: []string{"writer"}}, Actors: 1,
		Offer: func(s ModelState, i int) (string, int) {
			if s != 0 {
				return "", 0
			}
			return "write", 1
		},
		Resume: func(s ModelState, c Choice) ModelState { return 1 },
	}
	change := changedResult()
	run := func(s Script) (MutationResult, error) {
		return change.Run(func(ModelConfig) (Stats, error) {
			_, err := s.Resolve(m)
			return Stats{}, err
		})
	}
	for _, d := range []int{-1, 0, 1} {
		var clock Script
		clock.Advance(time.Duration(d))
		r, err := run(clock)
		if (err == nil) != (d > 0) || (r.Failure != nil) != (d > 0) {
			t.Errorf("advance %d: %+v %v", d, r, err)
		}
	}
	var twice Script
	twice.Run("writer")
	twice.Run("writer")
	if r, err := run(twice); err != nil || r.Failure == nil {
		t.Fatalf("unmet expectation: %+v %v", r, err)
	}
	var unknown Script
	unknown.Expect("missing")
	if r, err := run(unknown); err == nil || r.Failure != nil {
		t.Fatalf("unknown predicate: %+v %v", r, err)
	}
}

func TestTracePanicIsNotDetection(t *testing.T) {
	change := changedResult()
	for _, schedule := range []string{"", "0"} {
		opts := Options{Schedule: schedule, Trace: func([]Choice) { panic("trace") }}
		for _, run := range []func(ModelConfig) (Stats, error){
			func(ModelConfig) (Stats, error) { return twoWriters().Explore(opts) },
			func(ModelConfig) (Stats, error) {
				return Explore(t, func(s *Scenario) { s.Go("actor", func(*Actor) {}) }, opts)
			},
		} {
			r, err := change.Run(run)
			f, ok := errors.AsType[*Failure](err)
			if !ok || r.Failure != nil {
				t.Errorf("trace counted as detection: %v", err)
				continue
			}
			if _, err := f.ReplayOptions(); err == nil || f.Matches(f) {
				t.Error("trace panic can replay without callback")
			}
		}
	}
}

func changedResult() SourceMutation {
	return SourceMutation{"source_mutation_test.go", "want !=" + " 41", "want != 42"}
}

func deeperRecursion() SourceMutation {
	return SourceMutation{"source_mutation_test.go", "mutationDepth(n) != " + "n", "mutationDepth(n+200) != n+200"}
}

func missingOverlay() ModelConfig { return ModelConfig{Overlay: map[string][]byte{"missing.go": nil}} }

func TestSourceMutationConfig(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile("prog.go", []byte("var x = 1"), 0600); err != nil {
		t.Fatal(err)
	}
	change := SourceMutation{"prog.go", "1", "2"}
	cfg, err := change.Config()
	if err != nil {
		t.Fatal(err)
	}
	path, err := filepath.Abs(change.File)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(cfg.Overlay[path]); got != "var x = 2" {
		t.Fatal(got)
	}
	clear(cfg.Overlay[path])
	_, err = change.Run(func(next ModelConfig) (Stats, error) {
		if got := string(next.Overlay[path]); got != "var x = 2" {
			t.Fatal(got)
		}
		return Stats{}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
