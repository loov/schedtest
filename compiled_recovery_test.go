package schedtest

import "testing"

func TestCompiledActorRecovery(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	t.Run("SharedMemory", func(t *testing.T) {
		runGoTests(t, dir, "TestFaultSharedMemory")
	})
	runStructCase(t, fixturePackage(dir), "RecoveredResult", "recoverResult", recoveredFields)
}

func TestCompiledRecoveryLoop(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	fn := loadTestPackage(t, dir).Func("RecoveryLoop")
	compareFixedFixture(t, dir, "_checks/recovery_loop.go", fixedWithModel(t, fn), fn)
}
