package schedtest

import "testing"

func TestCompiledEffects(t *testing.T) {
	const dir = "internal/ssac/testdata/effects"
	runGoTests(t, dir, "TestCompiledRuntimeFaultReplay", "TestCompiledClockBeforeRelease", "TestCompiledSetupOperandOrder", "TestCompiledStringAccess", "TestCompiledRecoverRuntimeFaults")
}
