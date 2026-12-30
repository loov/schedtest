package schedtest

import (
	_ "embed"
	"fmt"
	"testing"
)

//go:embed internal/modeltest/_checks/atomic_projection.go
var probeAtomicProjection []byte

//go:embed internal/modeltest/_checks/publication.go
var probePublication []byte

//go:embed internal/modeltest/_checks/wait_counts.go
var probeWaitCounts []byte

func TestFixedAtomicModel(t *testing.T) {
	runModelProbes(t, []modelProbe{
		modelGraph("TestAtomic", 28, 44, 17, 45),
		{"OperandOrder", "TestOperandOrderActors", "atomic", graph(12, 18, 7, 10)},
		{"FusedSend", "fusedSend", "", graph(17, 25, 9, 18)},
	})
}

func TestFixedNativeProjection(t *testing.T) {
	fn := fixtureSetup(t, loadTestPackage(t, modelDir).Func("TestNativeProjection"), "")
	compareFixedFixture(t, modelDir, probeAtomicProjection, fixedWithModel(t, fn), fn)
}

func TestFixedMutation(t *testing.T) {
	pkg := fixturePackage(modelDir)
	for _, tc := range []struct {
		name     string
		deadlock bool
	}{
		{"publish", false},
		{"reuse", false},
		{"increment", false},
		{"readCursor", false},
		{"notification", true},
	} {
		name := tc.name
		t.Run(name, func(t *testing.T) {
			fn := pkg(t).Func(name)
			code, err := compileFixedSetup(fn)
			if err != nil {
				t.Fatal(err)
			}
			code = fmt.Appendf(code, "\nvar mutationSSA = %s\nconst deadlockSSA = %t\n", name, tc.deadlock)
			compareFixedFixture(t, modelDir, probePublication, code, fn)
		})
	}
}

const atomicDir = "internal/compilertest/atomics"

func TestFixedWaitGroupModel(t *testing.T) {
	pkg := fixturePackage(modelDir)
	runModelProbes(t, []modelProbe{
		{"Dependencies", "TestDependencies", "wait", graph(4, 5, 2, 2)},
		{"LostUpdate", "lostUpdate", "", graph(8, 13, 6, 6)},
	})

	// These setups block with the default model. The original replacement
	// tests supply a different implementation of Done that subtracts two.
	for _, tc := range []struct {
		name, test string
		row        string
		remaining  int
	}{
		{"Direct", "TestReplacedOperation", "call", 1},
		{"Deferred", "TestReplacedOperation", "defer", 1},
		{"WaitReason", "TestWaitReason", "", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fn := fixtureSetup(t, pkg(t).Func(tc.test), tc.row)
			code := fixedWithModel(t, fn)
			code = fmt.Appendf(code, "\nconst remainingSSA = %d\n", tc.remaining)
			compareFixedFixture(t, modelDir, probeWaitCounts, code, fn)
		})
	}
}

//go:embed internal/modeltest/_checks/cond_replay.go
var probeCondReplay []byte

//go:embed internal/modeltest/_checks/lock_loop.go
var probeLockLoop []byte

//go:embed internal/modeltest/_checks/try_replay.go
var probeTryReplay []byte

func TestFixedConditionModel(t *testing.T) {
	runModelProbes(t, []modelProbe{
		modelGraph("TestSignalAndBroadcast", 7, 10, 4, 4),
		modelGraph("TestWaiterSets", 28, 52, 25, 50),
		modelGraph("TestSignalInSetup", 2, 2, 1, 1),
	})
}

// These scenarios can lose a notification. When the waiter gets there
// first, the last two panic instead. Check both orders, including a
// channel rendezvous initiated by either side after Broadcast.
func TestFixedConditionReplay(t *testing.T) {
	pkg := fixturePackage(modelDir)
	for _, tc := range []struct {
		name, blocked string
		awake         []string
	}{
		{"TestConditionWaitGraph", "0,0,0", nil},
		{"TestWakeHistory", "1,1,0,0", []string{"0,0,1,1,0"}},
		{"TestChannelAfterCondHistory", "1,1,1,0,0", []string{"0,0,1,1,0,1,1,0", "0,0,1,1,1,0,0"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fn := fixtureSetup(t, pkg(t).Func(tc.name), "")
			code := fixedWithModel(t, fn)
			code = fmt.Appendf(code, "\nconst blockedSSA = %q\nvar awakeSSA = %#v\n", tc.blocked, tc.awake)
			compareFixedFixture(t, modelDir, probeCondReplay, code, fn)
		})
	}
}

func TestFixedLocalLockLoop(t *testing.T) {
	fn := fixtureSetup(t, loadTestPackage(t, modelDir).Func("TestLoopLocal"), "")
	compareFixedFixture(t, modelDir, probeLockLoop, fixedWithModel(t, fn), fn)
}

func TestFixedRWMutexModel(t *testing.T) {
	runModelProbes(t, []modelProbe{
		modelGraph("fusedWriter", 17, 25, 9, 16),
		modelGraph("queuedWriters", 60, 109, 51, 224),
		modelGraph("TestUncontendedWriteLock", 2, 2, 1, 1),
		{"TestDependencies", "TestDependencies", "writer", graph(8, 12, 5, 6)},
	})
}

func TestFixedTryLockReplay(t *testing.T) {
	pkg := loadTestPackage(t, modelDir)
	// In "load then Unlock", TryLock can fail after the holder
	// reads stopped but before the holder releases the lock.
	fn := fixtureSetup(t, pkg.Func("TestLitmus"), "load then Unlock")
	compareFixedFixture(t, modelDir, probeTryReplay, fixedWithModel(t, fn), fn)
}
