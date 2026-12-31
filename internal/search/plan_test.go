package search

import "testing"

func TestPlanRefusesCoverage(t *testing.T) {
	m := twoWriters()
	m.bind.Goals = []Goal[[2]int]{{"g", func([2]int) bool { return true }}}
	if CheckPlan(&m) == nil {
		t.Fatal("skipped goals")
	}
}
