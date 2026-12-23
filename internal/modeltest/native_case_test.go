package modeltest

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

func TestNativeCaseCopy(t *testing.T) {
	x := 1
	m, err := schedtest.CompileCase(&x, func(s *schedtest.Scenario, n *int) {
		s.Go("actor", func(a *schedtest.Actor) {
			if *n == 1 {
				a.Fatal("one")
			}
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	x = 2
	_, failure := m.Explore(schedtest.Options{})
	replay, err := m.ReplayNative(t, failure)
	if err != nil || !replay.Reproduced {
		t.Fatal(failure, replay.Native, err)
	}
}

type replayCounter struct{ N int }

func (x *replayCounter) Invariant() bool { return x.N < 2 }

func TestNativeCaseInvariant(t *testing.T) {
	x := &replayCounter{1}
	m, err := schedtest.CompileCase(x, func(s *schedtest.Scenario, x *replayCounter) {
		s.Invariant(func() bool { return x.N < 2 })
		s.Go("actor", func(*schedtest.Actor) { x.N++ })
	})
	if err != nil {
		t.Fatal(err)
	}
	_, failure := m.Explore(schedtest.Options{})
	for range 2 {
		replay, err := m.ReplayNative(t, failure)
		if err != nil || !replay.Reproduced || x.N != 1 {
			t.Fatal(failure, replay.Native, err)
		}
	}
}
func TestNativeCaseConfig(t *testing.T) {
	cfg := schedtest.ModelConfig{Replace: map[string]string{"modeltest.countSetup": "skipCount"}}
	m, err := schedtest.CompileCaseWithConfig(cfg, struct{}{}, countedLostUpdate)
	if err != nil {
		t.Fatal(err)
	}
	clear(cfg.Replace)
	_, failure := m.Explore(schedtest.Options{})
	for range 2 {
		replay, err := m.ReplayNative(t, failure)
		if err != nil || !slices.Equal(replay.Replacements, []string{"modeltest.countSetup"}) {
			t.Fatal(replay.Replacements, err)
		}
		replay.Replacements[0] = "changed"
	}
	src, err := os.ReadFile("native_case_test.go")
	if err != nil {
		t.Fatal(err)
	}
	cfg = schedtest.ModelConfig{Overlay: map[string][]byte{"native_case_test.go": src}}
	m, err = schedtest.CompileCaseWithConfig(cfg, struct{}{}, func(s *schedtest.Scenario, _ struct{}) { s.Go("actor", func(a *schedtest.Actor) { a.Fatal("bad") }) })
	if err != nil {
		t.Fatal(err)
	}
	clear(cfg.Overlay)
	_, failure = m.Explore(schedtest.Options{})
	if _, err := m.ReplayNative(t, failure); err == nil || !strings.Contains(err.Error(), "overlay") {
		t.Error(err)
	}
}
