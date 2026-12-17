package schedtest

import (
	"strings"
	"testing"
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
	change := SourceMutation{"source_mutation_test.go", "want !=" + " 41", "want != 42"}
	for range 2 {
		if _, err := search(ModelConfig{}); err != nil {
			t.Fatal(err)
		}
		r, err := change.Run(search)
		if err != nil || r.Failure == nil || !strings.Contains(r.Failure.Cause.Error(), "changed result") {
			t.Fatalf("%+v %v", r, err)
		}
	}
	if _, err := search(ModelConfig{Overlay: map[string][]byte{"missing.go": nil}}); err == nil {
		t.Fatal("ignored overlay")
	}
	change.Before = "want"
	if _, err := change.Run(search); err == nil {
		t.Fatal("ambiguous edit")
	}
}
