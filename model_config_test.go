package schedtest

import (
	"os"
	"strings"
	"sync"
	"testing"
)

func plainOperation()  {}
func lockedOperation() { var mu sync.Mutex; mu.Lock(); mu.Unlock() } //nolint:staticcheck // The directive check looks for the lock.
func otherOperation()  {}

func TestDirectiveReplacementChain(t *testing.T) {
	cfg := ModelConfig{Replace: map[string]string{
		"schedtest.plainOperation":  Replacement(lockedOperation),
		"schedtest.lockedOperation": Replacement(otherOperation),
	}}
	m, err := cfg.Compile(func(s *Scenario) {
		s.Go("check", func(*Actor) {
			duringContract(plainOperation)
			lockedOperation()
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	if !managed(m).directivesLock() {
		t.Error("missed the lock in the first replacement")
	}
	for _, fn := range managed(m).functions {
		if managed(m).funcs[fn] == nil {
			t.Errorf("skipped %s during block binding", fn)
		}
	}
}

func rejectedBranch(s *Scenario) {
	s.Go("environment", func(*Actor) { _ = os.Getenv("HOME") })
}

func TestReject(t *testing.T) {
	cfg := ModelConfig{Reject: []string{"os.Getenv"}}
	m, err := cfg.Compile(rejectedBranch)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Explore(Options{}); err == nil || !strings.Contains(err.Error(), "unexpected call to os.Getenv") {
		t.Fatalf("expected rejected call, got %v", err)
	}
	cfg.Reject = []string{"os.Getwd"}
	if _, err := cfg.Compile(rejectedBranch); err == nil || !strings.Contains(err.Error(), "unused rejection") {
		t.Fatalf("expected stale rejection, got %v", err)
	}
}

var modelPool sync.Pool

func newBuffer() any { return new(int) }

func TestPoolPolicies(t *testing.T) {
	for _, reuse := range []bool{false, true} {
		cfg := ModelConfig{Pools: map[string]string{"schedtest.modelPool": Replacement(newBuffer)}, ReusePools: reuse}
		var scenario = func(s *Scenario) {
			s.Go("put", func(a *Actor) {
				p := modelPool.Get().(*int)
				*p = 17
				modelPool.Put(p)
				a.Step("reused")
				if *modelPool.Get().(*int) != 17 {
					a.Fatal("discarded")
				}
				if *modelPool.Get().(*int) != 0 {
					a.Fatal("stale")
				}
			})
		}
		m, err := cfg.Compile(scenario)
		if err != nil {
			t.Fatal(err)
		}
		_, err = m.Explore(Options{})
		if (err == nil) != reuse {
			t.Fatal(reuse, err)
		}
	}
}

func TestPoolInterleavings(t *testing.T) {
	cfg := ModelConfig{Pools: map[string]string{"schedtest.modelPool": ""}, ReusePools: true}
	cfg.Check(t, func(s *Scenario) {
		taken := false
		s.Go("owner", func(*Actor) {
			modelPool.Put(new(int))
			modelPool.Get()
		})
		s.Go("borrower", func(*Actor) { taken = modelPool.Get() != nil })
		s.Cover("borrower wins", func() bool { return taken })
	}, Options{})
}
