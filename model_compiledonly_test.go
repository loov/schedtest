//go:build schedtest_compiledonly || schedtest_ssa

package schedtest

import (
	"strings"
	"testing"
)

// An older generator can still add registrations to a mixed package.
// No compiled build may select one, even if a scenario has no SSA site.
func TestCompiledOnly(t *testing.T) {
	setup := func(*Scenario) {}
	RegisterPlan(setup, func() Plan[int] { t.Fatal("generated plan selected"); return Plan[int]{} })
	if lookupPlan(setup) != nil {
		t.Fatal("registered a generated plan")
	}
	const key = "compiled-only"
	RegisterBlock(key, nil)
	RegisterRegion(key, nil)
	if _, ok := compiled.Load(key); ok {
		t.Error("registered a legacy block")
	}
	if _, ok := compiledRegions.Load(key); ok {
		t.Error("registered a legacy region")
	}
	if _, err := (ModelConfig{}).prepareMachine(setup, nil, nil, nil, nil); err == nil || !strings.Contains(err.Error(), "RunTest") {
		t.Fatalf("missing compiled graph: %v", err)
	}
}
