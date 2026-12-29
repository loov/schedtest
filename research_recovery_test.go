package schedtest

import "testing"

func TestStudyActorRecovery(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	t.Run("SharedMemory", func(t *testing.T) {
		runTestCommand(t, dir, "go", "test", "-count=1", "-run", "^TestFaultSharedMemory$", ".")
	})
	pkg := loadTestPackage(t, dir)
	fn := pkg.Func("RecoveredResult")
	t.Run("inline", func(t *testing.T) {
		compareFixedStudy(t, dir, "actorrecover", fixedWithModel(t, fn))
	})
	t.Run("frame", func(t *testing.T) {
		compareFixedStudy(t, dir, "actorrecover", frameCode(t, fn, pkg.Func("recoverResult")))
	})
}

func TestStudyRecoveryLoop(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	fn := loadTestPackage(t, dir).Func("RecoveryLoop")
	compareFixedStudy(t, dir, "recoveryloop", fixedWithModel(t, fn))
}
