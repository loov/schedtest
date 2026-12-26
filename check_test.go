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
		if lookupPlan(setup[0]) == nil || lookupPlan(setup[1]) != nil {
			t.Errorf("different callbacks shared a plan (method %t)", method)
		}
	}
	RegisterPlan(planSetup, func() Plan[int] { return Plan[int]{} })
	t.Cleanup(func() { plans.Delete(reflect.ValueOf(planSetup)) })
	if lookupPlan(planSetup) == nil {
		t.Fatal("missing named plan")
	}
}
