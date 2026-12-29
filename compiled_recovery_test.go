package schedtest

import "testing"

func TestCompiledActorRecovery(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	t.Run("SharedMemory", func(t *testing.T) {
		runGoTests(t, dir, "TestFaultSharedMemory")
	})
	pkg := loadTestPackage(t, dir)
	fn := pkg.Func("RecoveredResult")
	t.Run("inline", func(t *testing.T) {
		compareFixedFixture(t, dir, "actorrecover", fixedWithModel(t, fn), fn)
	})
	t.Run("frame", func(t *testing.T) {
		compareFixedFixture(t, dir, "actorrecover", frameCode(t, fn, pkg.Func("recoverResult")), fn)
	})
}

func TestCompiledRecoveryLoop(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	fn := loadTestPackage(t, dir).Func("RecoveryLoop")
	compareFixedFixture(t, dir, "recoveryloop", fixedWithModel(t, fn), fn)
}
