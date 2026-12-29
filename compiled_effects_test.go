package schedtest

import "testing"

func TestCompiledEffects(t *testing.T) {
	const dir = "internal/ssac/testdata/effects"
	// A fallback would silently compare two managed executions. Keep
	// the fixture eligible for fixed emission as it grows.
	pkg := loadTestPackage(t, dir)
	roots := setupRoots(pkg)
	if len(roots) == 0 {
		t.Fatal("missing specialization fixtures")
	}
	for _, fn := range roots {
		if _, err := compileFixedSetup(fn); err != nil {
			t.Errorf("%s: %v", fn, err)
		}
	}
	runGoTests(t, dir,
		"TestCompiledRuntimeFaultReplay",
		"TestCompiledClockBeforeRelease",
		"TestCompiledSetupOperandOrder",
		"TestCompiledStringAccess",
		"TestCompiledRecoverRuntimeFaults",
	)
}
