package schedtest

import (
	_ "embed"
	"fmt"
	"testing"
)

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
	runModelProbes(t, []modelProbe{
		{"Projection", "TestNativeProjection", "", pairedProbe("Projection")},
	})
}

func TestFixedMutation(t *testing.T) {
	runModelProbes(t, []modelProbe{
		{"publish", "publish", "", pairedProbe("Publication", false)},
		{"reuse", "reuse", "", pairedProbe("Publication", false)},
		{"increment", "increment", "", pairedProbe("Publication", false)},
		{"readCursor", "readCursor", "", pairedProbe("Publication", false)},
		{"notification", "notification", "", pairedProbe("Publication", true)},
	})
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
			check := func(t *testing.T, code []byte) {
				t.Helper()
				code = fmt.Appendf(code, "\nconst remainingSSA = %d\n", tc.remaining)
				compareFixedFixture(t, modelDir, probeWaitCounts, code, fn)
			}
			t.Run("fixed", func(t *testing.T) { check(t, fixedWithModel(t, fn)) })
			t.Run("typed", func(t *testing.T) {
				cfg, err := typedSettings(fn, false)
				if err != nil {
					t.Fatal(err)
				}
				src, err := cfg.Machine(fn)
				if err != nil {
					t.Fatal(err)
				}
				check(t, appendModelFactory(fn, src.Bind("")))
			})
		})
	}
}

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
	runModelProbes(t, []modelProbe{
		{"TestConditionWaitGraph", "TestConditionWaitGraph", "", pairedProbe("Condition", "0,0,0", []string(nil))},
		{"TestWakeHistory", "TestWakeHistory", "", pairedProbe("Condition", "1,1,0,0", []string{"0,0,1,1,0"})},
		{"TestChannelAfterCondHistory", "TestChannelAfterCondHistory", "", pairedProbe("Condition", "1,1,1,0,0", []string{"0,0,1,1,0,1,1,0", "0,0,1,1,1,0,0"})},
	})
}

func TestFixedLocalLockLoop(t *testing.T) {
	runModelProbes(t, []modelProbe{
		{"LockLoop", "TestLoopLocal", "", pairedProbe("LockLoop")},
	})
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
	// Moving the unlock before the try lets the second actor acquire the mutex.
	runModelProbes(t, []modelProbe{
		{"TryLock", "TestLitmus", "load then Unlock", pairedProbe("Litmus", "0,0,0,1,1,1,0,1,0", "0,0,0,1,1,0,1,0")},
	})
}
