package schedtest

import (
	"reflect"
	"testing"
)

type planReceiver int

func (planReceiver) setup(*Scenario) {}
func planSetup(*Scenario)            {}

func TestPlanIdentity(t *testing.T) {
	for _, method := range []bool{false, true} {
		var setup [2]func(*Scenario)
		for i := range setup {
			if method {
				setup[i] = planReceiver(i).setup
			} else {
				setup[i] = func(s *Scenario) { s.Invariant(func() bool { return i == 0 }) }
			}
		}
		RegisterPlan(setup[0], func() Plan[int] { return Plan[int]{} })
		t.Cleanup(func() { plans.Delete(reflect.ValueOf(setup[0])) })
		if found := lookupPlan(setup[0]) != nil; found == compiledOnly || lookupPlan(setup[1]) != nil {
			t.Errorf("wrong callback registration (method %t, compiled-only %t)", method, compiledOnly)
		}
	}
	RegisterPlan(planSetup, func() Plan[int] { return Plan[int]{} })
	t.Cleanup(func() { plans.Delete(reflect.ValueOf(planSetup)) })
	if found := lookupPlan(planSetup) != nil; found == compiledOnly {
		t.Fatalf("wrong named plan registration (compiled-only %t)", compiledOnly)
	}
}
