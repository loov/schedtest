package app

import (
	"strings"
	"testing"

	"app/core"
	"dep"
	"mid"
	"plain"

	"github.com/loov/schedtest"
)

const negative = "dep.go:12: T invariant t.N >= 0"

func check(t *testing.T, cfg schedtest.ModelConfig, scenario func(*schedtest.Scenario), want string) {
	t.Helper()
	m, err := cfg.Compile(scenario)
	if err == nil {
		r, failed := m.Explore(schedtest.Options{})
		if failed == nil && !r.Complete {
			t.Fatal("incomplete search")
		}
		err = failed
	}
	if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
		t.Errorf("got %v, want %q", err, want)
	}
}

func TestInvariant(t *testing.T) {
	check(t, schedtest.ModelConfig{}, func(s *schedtest.Scenario) {
		x := &dep.T{}
		s.Go("a", func(*schedtest.Actor) { x.Mu.Lock(); x.N--; x.Mu.Unlock() })
	}, negative)
	check(t, schedtest.ModelConfig{}, func(s *schedtest.Scenario) {
		x := &dep.T{N: 1}
		s.Go("a", func(*schedtest.Actor) { x.Mu.Lock(); x.N--; x.Mu.Unlock() })
	}, "")
}

func TestLockOrder(t *testing.T) {
	check(t, schedtest.ModelConfig{}, func(s *schedtest.Scenario) {
		x, l := &dep.T{}, &dep.L{}
		s.Go("a", func(*schedtest.Actor) { x.Mu.Lock(); l.Mu.Lock(); l.Mu.Unlock(); x.Mu.Unlock() })
	}, "dep.go:20")
	check(t, schedtest.ModelConfig{}, func(s *schedtest.Scenario) {
		x, l := &dep.T{}, &dep.L{}
		s.Go("a", func(*schedtest.Actor) { l.Mu.Lock(); x.Mu.Lock(); x.Mu.Unlock(); l.Mu.Unlock() })
	}, "")
}

func TestFunction(t *testing.T) {
	check(t, schedtest.ModelConfig{}, func(s *schedtest.Scenario) {
		s.Go("a", func(*schedtest.Actor) { dep.Check(-1) })
	}, "Check requires v > 0, called from app_test.go")
	check(t, schedtest.ModelConfig{}, func(s *schedtest.Scenario) {
		x := &dep.T{N: 3}
		s.Go("a", func(*schedtest.Actor) { x.Mu.Lock(); x.Take(1); x.Mu.Unlock() })
	}, "")
}

func fakeCheck(v int) {}

func fakeDouble(v int) int { return v + v }

func TestReplace(t *testing.T) {
	check(t, schedtest.ModelConfig{Replace: map[string]string{"dep.Check": "fakeCheck"}}, func(s *schedtest.Scenario) {
		s.Go("a", func(*schedtest.Actor) { dep.Check(-1) })
	}, "")
	check(t, schedtest.ModelConfig{}, func(s *schedtest.Scenario) {
		s.Go("a", func(*schedtest.Actor) { dep.Double(1) })
	}, "unsupported external call plain.Double")
	check(t, schedtest.ModelConfig{Replace: map[string]string{"plain.Double": "fakeDouble"}}, func(s *schedtest.Scenario) {
		s.Go("a", func(*schedtest.Actor) { dep.Double(1) })
	}, "")
}

// TestPlain keeps the functions of a package without contracts out.
func TestPlain(t *testing.T) {
	check(t, schedtest.ModelConfig{}, func(s *schedtest.Scenario) {
		x := &plain.P{}
		s.Go("a", func(*schedtest.Actor) { x.N-- })
	}, "")
	check(t, schedtest.ModelConfig{}, func(s *schedtest.Scenario) {
		s.Go("a", func(*schedtest.Actor) { plain.Double(1) })
	}, "unsupported external call plain.Double")
}

// TestIndirect reaches the types through a package without contracts.
func TestIndirect(t *testing.T) {
	check(t, schedtest.ModelConfig{}, func(s *schedtest.Scenario) {
		var x mid.Alias
		s.Go("a", func(*schedtest.Actor) { x.Mu.Lock(); x.N--; x.Mu.Unlock() })
	}, negative)
	check(t, schedtest.ModelConfig{}, func(s *schedtest.Scenario) {
		var x mid.Holder
		s.Go("a", func(*schedtest.Actor) { x.T.Mu.Lock(); x.T.N--; x.T.Mu.Unlock() })
	}, negative)
	check(t, schedtest.ModelConfig{}, func(s *schedtest.Scenario) {
		x := mid.Pointer{T: new(dep.T)}
		s.Go("a", func(*schedtest.Actor) { x.T.Mu.Lock(); x.T.N--; x.T.Mu.Unlock() })
	}, negative)
	check(t, schedtest.ModelConfig{}, func(s *schedtest.Scenario) {
		var x mid.Boxed
		s.Go("a", func(*schedtest.Actor) { x.Items[1].Mu.Lock(); x.Items[1].N--; x.Items[1].Mu.Unlock() })
	}, negative)
	check(t, schedtest.ModelConfig{}, func(s *schedtest.Scenario) {
		var x mid.Core
		var c *core.C = &x.C // one type on both paths
		c.N = 0
		s.Go("a", func(*schedtest.Actor) { x.C.Mu.Lock(); x.C.N--; x.C.Mu.Unlock() })
	}, "core.go:8: C invariant c.N >= 0")
	check(t, schedtest.ModelConfig{}, func(s *schedtest.Scenario) {
		var x mid.Holder
		x.T.N = 1
		s.Go("a", func(*schedtest.Actor) { x.T.Mu.Lock(); x.T.N--; x.T.Mu.Unlock() })
	}, "")
}
