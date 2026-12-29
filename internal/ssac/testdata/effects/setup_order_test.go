package effects

import (
	"testing"

	st "github.com/loov/schedtest"
)

type setupOrderRecord struct{ n int }

func changeSetupOrder(p *int) *setupOrderRecord {
	*p = 1
	return &setupOrderRecord{}
}

func setupOperandOrder(s *st.Scenario) {
	var x int
	y := x + changeSetupOrder(&x).n
	s.Go("actor", func(a *st.Actor) { a.Choose("pick", y+1) })
}

func TestCompiledSetupOperandOrder(t *testing.T) {
	compareSpecializedTraces(t, setupOperandOrder, 2)
	compareSpecializedTraces(t, setupOrderedHelper, 2)
	compareSpecializedTraces(t, setupSavedOperand, 1)
}

func setupOrderedHelper(s *st.Scenario) {
	setupOperandOrder(s)
}

func setupSavedOperand(s *st.Scenario) {
	var x int
	y := x
	changeSetupOrder(&x)
	s.Go("actor", func(a *st.Actor) { a.Choose("pick", y+1) })
}
