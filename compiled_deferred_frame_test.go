package schedtest

import "testing"

func TestCompiledDeferredFrames(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	pkg := loadTestPackage(t, dir)
	for _, tc := range []struct {
		setup, helper, fixture   string
		states, steps, runs, all int
	}{
		{"DeferredPair", "deferredPair", "deferredpair", 61, 61, 16, 16},
		{"DeferredElement", "deferredElement", "deferredelement", 60, 100, 42, 252},
	} {
		t.Run(tc.setup, func(t *testing.T) {
			fn := pkg.Func(tc.setup)
			check := func(t *testing.T, code []byte) {
				t.Helper()
				checkFixedFixture(t, dir, tc.fixture, code)
				checkCompiledGraph(t, dir, fn, code, tc.states, tc.steps, tc.runs, tc.all, 0)
			}
			t.Run("expanded", func(t *testing.T) { check(t, fixedWithModel(t, fn)) })
			t.Run("framed", func(t *testing.T) {
				code := frameCode(t, fn, pkg.Func(tc.helper))
				if tc.setup == "DeferredElement" {
					checkFixedFixture(t, dir, "deferstack", code)
				}
				check(t, code)
			})
		})
	}
}
