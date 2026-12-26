package modeltest

import (
	"slices"
	"strings"
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/modeltest/testdata/typeonly"
)

// TestTypeInvariantOtherPackage checks the invariant of a type whose
// package the scenario uses for nothing else.
func TestTypeInvariantOtherPackage(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		p := &typeonly.Pair{}
		s.Go("a", func(*schedtest.Actor) { p.A = 1 })
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Explore(schedtest.Options{}); err == nil || !strings.Contains(err.Error(), "Pair invariant p.A == p.B") {
		t.Fatal(err)
	}
}

// TestTypeInvariantUnsupported checks that an invariant the model cannot
// run rejects only the scenarios that hold a value of its type.
func TestTypeInvariantUnsupported(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		l := &typeonly.Link{}
		s.Go("a", func(*schedtest.Actor) { l.N++ })
	}, schedtest.Options{})
	schedtest.Check(t, func(s *schedtest.Scenario) {
		l := &typeonly.Link{}
		var panels []typeonly.Panel
		s.Go("a", func(a *schedtest.Actor) {
			if l.Gauge != nil || len(panels) != 0 {
				a.Fatal("found a gauge")
			}
		})
	}, schedtest.Options{})

	type alias = typeonly.Gauge
	for name, setup := range map[string]func(*schedtest.Scenario){
		"pointer": func(s *schedtest.Scenario) {
			g := &typeonly.Gauge{}
			s.Go("a", func(*schedtest.Actor) { _ = g.R })
		},
		"nested": func(s *schedtest.Scenario) {
			p := &typeonly.Panel{}
			s.Go("a", func(*schedtest.Actor) { _ = p.Spare })
		},
		"slice": func(s *schedtest.Scenario) {
			p := make([]typeonly.Panel, 2)
			s.Go("a", func(*schedtest.Actor) { _ = len(p) })
		},
		"append": func(s *schedtest.Scenario) {
			var panels []typeonly.Panel
			panels = append(panels, panels...)
			s.Go("a", func(*schedtest.Actor) { _ = len(panels) })
		},
		"grow": func(s *schedtest.Scenario) {
			panels := slices.Grow([]typeonly.Panel(nil), 2)
			s.Go("a", func(*schedtest.Actor) { _ = len(panels) })
		},
		"length": func(s *schedtest.Scenario) {
			n := new(typeonly.Link).N
			panels := make([]typeonly.Panel, n)
			s.Go("a", func(*schedtest.Actor) { _ = len(panels) })
		},
		"alias": func(s *schedtest.Scenario) {
			g := new(alias)
			s.Go("a", func(*schedtest.Actor) { _ = g.R })
		},
		"global": func(s *schedtest.Scenario) {
			s.Go("a", func(*schedtest.Actor) { panel.Spare = nil })
		},
		"method": func(s *schedtest.Scenario) {
			var m maker = gaugeMaker{}
			m.make()
			s.Go("a", func(*schedtest.Actor) {})
		},
	} {
		if _, err := schedtest.Compile(setup); err == nil || !strings.Contains(err.Error(), "math.Abs") {
			t.Errorf("%s: want a rejection, got %v", name, err)
		}
	}
	_, err := schedtest.CompileCase(&typeonly.Panel{}, func(s *schedtest.Scenario, p *typeonly.Panel) {
		s.Go("a", func(*schedtest.Actor) {})
	})
	if err == nil || !strings.Contains(err.Error(), "math.Abs") {
		t.Errorf("input: want a rejection, got %v", err)
	}
}

// panel is a global that holds a value with an invariant.
var panel typeonly.Panel

type maker interface{ make() any }

// gaugeMaker allocates a Gauge in a method that only an interface call
// reaches.
type gaugeMaker struct{}

func (gaugeMaker) make() any { return new(typeonly.Gauge) }

// TestTypeInvariantAlias checks the invariant of a value allocated through
// an alias declared in a function.
func TestTypeInvariantAlias(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		type alias = typeonly.Pair
		p := new(alias)
		s.Go("a", func(*schedtest.Actor) { p.A = 1 })
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Explore(schedtest.Options{}); err == nil || !strings.Contains(err.Error(), "Pair invariant p.A == p.B") {
		t.Fatal(err)
	}
}

// TestTypeInvariantAfterSetup checks that a value setup leaves broken
// fails, even when the first step repairs it, unless an actor's lock says
// it is not at rest.
func TestTypeInvariantAfterSetup(t *testing.T) {
	_, err := schedtest.Compile(func(s *schedtest.Scenario) {
		p := &typeonly.Pair{A: 1}
		s.Go("a", func(*schedtest.Actor) { p.B = 1 })
	})
	if err == nil || !strings.Contains(err.Error(), "after setup: invariant failed at typeonly.go:7: Pair invariant p.A == p.B, for complit.A") {
		t.Fatal(err)
	}
	schedtest.Check(t, func(s *schedtest.Scenario) {
		p := &pairs{items: []int{1}}
		p.mu.Lock()
		s.Go("a", func(*schedtest.Actor) {
			p.items = append(p.items, 1)
			p.mu.Unlock()
		})
	}, schedtest.Options{})
}

// TestScenarioInvariantAfterSetup checks that both runners first call a
// Scenario.Invariant after the first step.
func TestScenarioInvariantAfterSetup(t *testing.T) {
	schedtest.Both(t, func(s *schedtest.Scenario) {
		ready := false
		s.Go("a", func(*schedtest.Actor) { ready = true })
		s.Invariant(func() bool { return ready })
	})
}

// brokenPair returns an object that would fail its invariant in setup.
func brokenPair() *typeonly.Pair { return &typeonly.Pair{A: 1} }

func TestTypeInvariantContractStorage(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		//schedtest:assert brokenPair().A == 1
		//schedtest:assert (&[1]typeonly.Pair{{B: 1}})[0].B == 1
		s.Go("a", func(*schedtest.Actor) {})
	}, schedtest.Options{})

	// Dropping the same object in setup must still fail.
	_, err := schedtest.Compile(func(s *schedtest.Scenario) {
		//schedtest:assert brokenPair().A == 1
		brokenPair()
		s.Go("a", func(*schedtest.Actor) {})
	})
	if err == nil || !strings.Contains(err.Error(), "Pair invariant p.A == p.B") {
		t.Fatal(err)
	}
}
