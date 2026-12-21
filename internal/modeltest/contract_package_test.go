package modeltest

import (
	"os"
	"strings"
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/modeltest/testdata/contract"
)

// TestContractPackage checks contracts in an imported package.
func TestContractPackage(t *testing.T) {
	checkRun(t, func(s *schedtest.Scenario) {
		var g contract.Gauge
		s.Go("a", func(*schedtest.Actor) { g.Raise(2) })
		s.Go("b", func(*schedtest.Actor) { g.Lower(1) })
	}, "")
	checkRun(t, func(s *schedtest.Scenario) {
		var g contract.Gauge
		s.Go("a", func(*schedtest.Actor) { g.Raise(0) })
	}, "gauge.go:18: Gauge.Raise requires by > 0, called from contract_package_test.go:")
}

type gaugeAlias = contract.Gauge

// TestInvariantAlias checks a value whose field names its type by an
// alias from another package.
func TestInvariantAlias(t *testing.T) {
	checkRun(t, func(s *schedtest.Scenario) {
		var v struct{ g gaugeAlias }
		s.Go("a", func(*schedtest.Actor) { v.g.Skew() })
	}, "Gauge invariant g.level <= g.high")
}

// TestEnsuresGuardedElsewhere reads a field that only an earlier file of
// the package writes, where that file has contracts of its own.
func TestEnsuresGuardedElsewhere(t *testing.T) {
	const path = "testdata/contract/lower.go"
	src, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	changed := strings.Replace(string(src), "ok || !g.Unlimited", "ok || g.high >= 0", 1)
	cfg := schedtest.ModelConfig{Overlay: map[string][]byte{path: []byte(changed)}}
	_, err = cfg.Compile(func(s *schedtest.Scenario) {
		s.Go("a", func(*schedtest.Actor) {})
	})
	if want := "ensures reads g.high after Lower releases the lock"; err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("want %q, got %v", want, err)
	}
}

// TestLockOrderPackage takes the locks of an imported package that no
// scenario calls into.
func TestLockOrderPackage(t *testing.T) {
	checkRun(t, func(s *schedtest.Scenario) {
		var first contract.First
		var second contract.Second
		s.Go("a", func(*schedtest.Actor) {
			second.Mu.Lock()
			first.Mu.Lock()
		})
	}, "took contract.First.Mu while holding contract.Second.Mu, but the lock order at locks.go:5")
}
