package schedtest

import "testing"

func TestCompiledExitCases(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	pkg := loadTestPackage(t, dir)
	for _, tc := range []struct {
		setup, helper, fixture   string
		states, steps, runs, all int
	}{
		{"MixedExitDepths", "mixedExit", "_checks/mixed_exit.go", 38, 63, 29, 56},
		{"ChosenExit", "chooseExit", "_checks/chosen_exit.go", 24, 34, 16, 26},
	} {
		t.Run(tc.setup, func(t *testing.T) {
			fn := pkg.Func(tc.setup)
			checkFixedGraph(t, dir, fn, tc.states, tc.steps, tc.runs, tc.all)
			code := frameCode(t, fn, pkg.Func(tc.helper))
			checkCompiledGraph(t, dir, fn, code, tc.states, tc.steps, tc.runs, tc.all, 0)
			checkFixedFixture(t, dir, tc.fixture, code)
		})
	}
}
