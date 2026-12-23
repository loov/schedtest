package schedtest

import (
	"sync"
	"testing"
)

func plainOperation()  {}
func lockedOperation() { var mu sync.Mutex; mu.Lock(); mu.Unlock() } //nolint:staticcheck // The directive check looks for the lock.
func otherOperation()  {}

func TestDirectiveReplacementChain(t *testing.T) {
	defer haveBlocks.Store(haveBlocks.Load())
	haveBlocks.Store(true)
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
	if !m.model.directivesLock() {
		t.Error("missed the lock in the first replacement")
	}
	for _, fn := range m.model.functions {
		if m.model.funcs[fn] == nil {
			t.Errorf("skipped %s during block binding", fn)
		}
	}
}
