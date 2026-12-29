package agreement

import (
	"testing"

	"github.com/loov/schedtest"
)

func check(t *testing.T, setup func(*schedtest.Scenario), generated run, want string) {
	t.Helper()
	compare := nativeReference(t, setup, want)
	compare("generated", generated)
	for _, tc := range []struct {
		name string
		cfg  schedtest.ModelConfig
	}{
		{"reference", schedtest.ModelConfig{Mode: schedtest.ModelReference}},
		{"interpreter", schedtest.ModelConfig{Interpret: true}},
		{"compiled", schedtest.ModelConfig{}},
	} {
		m, err := tc.cfg.Compile(setup)
		if err != nil {
			t.Fatal(err)
		}
		if want == "" && tc.name == "compiled" && m.CompiledBlocks == 0 {
			t.Fatal("missing compiled blocks")
		}
		compare(tc.name, m.Explore)
	}
}

// TestAgreement covers a successful computation, an invariant failure and a
// blocked receive.
func TestAgreement(t *testing.T) {
	check(t, Compute, newCompute().Explore, "")
	check(t, Lost, newLost().Explore, "invariant")
	check(t, Stuck, newStuck().Explore, "deadlock")
}
