package schedtest

import (
	_ "embed"
	"fmt"
	"testing"

	"github.com/loov/schedtest/internal/fixturetest/fixtureargs"
	"golang.org/x/tools/go/ssa"
)

//go:embed internal/modeltest/_checks/wait_counts.go
var probeWaitCounts []byte

func TestSnapshotAtomicModel(t *testing.T) {
	runModelProbes(t, []modelProbe{
		modelGraph("TestAtomic", 28, 44, 17, 45),
		{"OperandOrder", "TestOperandOrderActors", "atomic", graph(12, 18, 7, 10)},
		{"FusedSend", "fusedSend", "", graph(17, 25, 9, 18)},
	})
}

func TestSnapshotNativeProjection(t *testing.T) {
	runModelProbes(t, []modelProbe{
		{"Projection", "TestNativeProjection", "", pairedProbe("Projection")},
	})
}

func TestSnapshotMutation(t *testing.T) {
	runModelProbes(t, []modelProbe{
		{"publish", "publish", "", pairedProbe("Publication", false)},
		{"reuse", "reuse", "", pairedProbe("Publication", false)},
		{"increment", "increment", "", pairedProbe("Publication", false)},
		{"readCursor", "readCursor", "", pairedProbe("Publication", false)},
		{"notification", "notification", "", pairedProbe("Publication", true)},
	})
}

func TestSnapshotWaitGroupModel(t *testing.T) {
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
			code := snapshotWithReference(t, fn)
			code = fmt.Appendf(code, "\nconst remainingSSA = %d\n", tc.remaining)
			compareSnapshotFixture(t, modelDir, probeWaitCounts, code, fn)
		})
	}
}

func TestSnapshotConditionModel(t *testing.T) {
	runModelProbes(t, []modelProbe{
		modelGraph("TestSignalAndBroadcast", 7, 10, 4, 4),
		modelGraph("TestWaiterSets", 28, 52, 25, 50),
		modelGraph("TestSignalInSetup", 2, 2, 1, 1),
	})
}

// These scenarios can lose a notification. When the waiter gets there
// first, the last two panic instead. Check both orders, including a
// channel rendezvous initiated by either side after Broadcast.
func TestSnapshotConditionReplay(t *testing.T) {
	runModelProbes(t, []modelProbe{
		{"TestConditionWaitGraph", "TestConditionWaitGraph", "", pairedProbe("Condition", "0,0,0", []string(nil))},
		{"TestWakeHistory", "TestWakeHistory", "", pairedProbe("Condition", "1,1,0,0", []string{"0,0,1,1,0"})},
		{"TestChannelAfterCondHistory", "TestChannelAfterCondHistory", "", pairedProbe("Condition", "1,1,1,0,0", []string{"0,0,1,1,0,1,1,0", "0,0,1,1,1,0,0"})},
	})
}

func TestSnapshotLocalLockLoop(t *testing.T) {
	runModelProbes(t, []modelProbe{
		{"LockLoop", "TestLoopLocal", "", pairedProbe("LockLoop")},
	})
}

func TestSnapshotRWMutexModel(t *testing.T) {
	runModelProbes(t, []modelProbe{
		modelGraph("fusedWriter", 17, 25, 9, 16),
		modelGraph("queuedWriters", 60, 109, 51, 224),
		modelGraph("TestUncontendedWriteLock", 2, 2, 1, 1),
		{"TestDependencies", "TestDependencies", "writer", graph(8, 12, 5, 6)},
	})
}

func TestSnapshotTryLockReplay(t *testing.T) {
	// Moving the unlock before the try lets the second actor acquire the mutex.
	runModelProbes(t, []modelProbe{
		{"TryLock", "TestLitmus", "load then Unlock", pairedProbe("Litmus", "0,0,0,1,1,1,0,1,0", "0,0,0,1,1,0,1,0")},
	})
}

func partitions(states, steps, reduced, edges int) machineChecks {
	return machineChecks{lanes: &fixtureargs.Lanes{States: states, Steps: steps, Reduced: reduced, Edges: edges, RejectedSwap: -1}}
}

func TestSnapshotLane(t *testing.T) {
	// The model first tries swapping workers and restarts when the reader
	// saves a pointer. The overlay pins them at entry.
	kept := partitions(11, 20, 11, 20)
	kept.graph = graphCheck(11, 20, 10, 12, 0)
	kept.skipLaneCompare = true
	slot := partitions(18, 28, 10, 14)
	sum := partitions(155, 370, 90, 195)
	failure := func(schedules ...string) machineChecks {
		return machineChecks{replay: &fixtureargs.Replay{Schedules: schedules}}
	}
	conflict := failure("0,0.1,1,1,1,2,2,0,2")
	runModelProbes(t, []modelProbe{
		{"KeptAddress", "TestLaneReferences", "other actor", kept},
		{"Slot", "TestLanesIndexUses", "slot", slot},
		{"Converted", "TestLanesIndexUses", "slot by plain number", slot},
		{"Sliced", "TestLanesIndexUses", "slot by slice", slot},
		{"Checked", "TestLanesIndexUses", "slot after a check", slot},
		{"TestLaneMutexKey", "TestLaneMutexKey", "", partitions(215, 540, 55, 105)},
		{"TestOperandOrderLanes", "TestOperandOrderLanes", "own", partitions(143, 352, 81, 184)},
		{"TestLaneWalkMatchesPersistentStates", "TestLaneWalkMatchesPersistentStates", "", partitions(211, 350, 112, 175)},
		{"TestIndependentEntry", "TestIndependentEntry", "", partitions(26, 54, 9, 12)},
		{"TestCachedWalk", "TestCachedWalk", "", partitions(624, 2000, 69, 140)},
		{"TestInferLanes", "inferIndependentLanes", "", partitions(8, 12, 5, 6)},
		{"TestEntryDependency", "TestEntryDependency", "", failure("0,0,1,1", "1,1,0,0")},
		{"TestLaneReadConflict", "TestLaneReadConflict", "", failure("0,0,3,3,0", "2,2,3,3,2")},
		{"KeptSum", "TestLaneKept", "sum", sum},
		{"KeptSumHelper", "TestLaneKept", "sum in a function", sum},
		{"KeptBoth", "TestLaneKept", "both", sum},
		{"KeptGlobal", "TestLaneKept", "package variable", failure("0,0.1,1,1,1,2,2,0,2,2")},
		{"KeptResult", "TestLaneKept", "result", conflict},
		{"KeptPointer", "TestLaneKept", "result by pointer", conflict},
		{"KeptMerge", "TestLaneKept", "merge", conflict},
		{"KeptBranch", "TestLaneKept", "branch", conflict},
		{"KeptOrder", "TestLaneKept", "order", conflict},
		{"KeptDifference", "TestLaneKept", "difference", conflict},
	})
}

func TestSnapshotLaneAlias(t *testing.T) {
	slot := partitions(18, 28, 10, 14)
	runModelProbes(t, []modelProbe{
		{"SlotByPointer", "TestLanesIndexUses", "slot by pointer", slot},
		{"SlotByStruct", "TestLanesIndexUses", "slot by struct", slot},
	})
}

func TestSnapshotLaneOrdered(t *testing.T) {
	// The first worker chooses one, then the second finishes
	// with zero. The first writes after the scan but before the
	// reader checks the result. Moving the write before the scan
	// must prevent the panic.
	order := machineChecks{replay: &fixtureargs.Replay{
		Passing:   []string{"0,0.1,1,1,1,0,2,2,2"},
		Schedules: []string{"0,0.1,1,1,1,2,2,0,2"},
	}}
	runModelProbes(t, []modelProbe{
		{"Half", "TestLaneKept", "half", order},
		{"SkippedSlot", "TestLaneKept", "skipped slot", order},
		{"DigitsGlobal", "TestLaneKept", "digits in memory", order},
		{"PositionFlag", "TestLaneKept", "flag of a position", order},
		{"CountAtPosition", "TestLaneKept", "count at a position", order},
		{"Bits", "TestLaneKept", "bits", order},
		{"Digits", "TestLaneKept", "digits", order},
		{"Even", "TestLaneKept", "even", order},
		{"Position", "TestLaneKept", "position", order},
		{"CountUntil", "TestLaneKept", "count until", order},
	})
}

func TestSnapshotLanePeer(t *testing.T) {
	peer := partitions(8, 12, 6, 8)
	slot := partitions(18, 28, 10, 14)
	runModelProbes(t, []modelProbe{
		{"Pointer", "TestLaneOther", "pointer", peer},
		{"Index", "TestLaneOther", "index", peer},
		{"Difference", "TestLanesIndexUses", "other slot", slot},
		{"Remainder", "TestLanesIndexUses", "other slot by remainder", slot},
	})
}

func TestSnapshotLaneRange(t *testing.T) {
	runModelProbes(t, []modelProbe{
		{"Count", "TestLaneKept", "count", partitions(155, 370, 90, 195)},
		{"Any", "TestLaneKept", "any", partitions(154, 369, 89, 194)},
		{"Largest", "TestLaneKept", "largest", partitions(154, 369, 89, 194)},
		{"LargestGlobal", "TestLaneKept", "largest in memory", partitions(165, 379, 95, 199)},
	})
}

func TestSnapshotInitialChannel(t *testing.T) {
	runModelProbes(t, []modelProbe{
		{"TestSelectVariants", "TestSelectVariants", "", pairedProbe("InitialChannel", false)},
		{"TestNativeImplicitChoice", "TestNativeImplicitChoice", "", pairedProbe("InitialChannel", true)},
	})
}

func TestSnapshotChannelGraphs(t *testing.T) {
	runModelProbes(t, []modelProbe{
		modelGraph("TestSelectCannotPark", 8, 12, 5, 6),
		modelGraph("TestChannels", 14, 20, 7, 12),
		{"TestBufferedHandoff", "TestBufferedHandoff", "full", graph(19, 30, 12, 25)},
	})
}

func TestSnapshotCaseChannelHistory(t *testing.T) {
	runModelProbes(t, []modelProbe{
		{"History", "TestChannelWaitHistory", "", snapshotProbe("ChannelHistory")},
	})
}

func TestTypedOnce(t *testing.T) {
	checkTyped(t, caseDir, false, []typedFixture{{"OnceStep", graph(19, 30, 12, 26)}, {"OnceAtomic", graph(19, 30, 12, 26)}})
}
func TestTypedLockAttempts(t *testing.T) {
	for _, shared := range []bool{false, true} {
		checkTyped(t, "internal/compilertest/lockanalysis", shared, []typedFixture{
			{"Plain", graph(3, 3, 1, 1)}, {"Writer", graph(5, 5, 1, 1)}, {"Reader", graph(3, 3, 1, 1)},
			{"NoProbe", graph(2, 2, 1, 1)}, {"Ignored", graph(5, 5, 1, 1)}, {"IgnoredRead", graph(3, 3, 1, 1)},
		})
	}
}

func TestTypedRWMutex(t *testing.T) {
	checkTyped(t, "internal/compilertest/setuplock", false, []typedFixture{
		{"Branch", graph(11, 18, 8, 16)}, {"Overlap", graph(27, 50, 24, 55)},
		{"Publish", graph(12, 20, 9, 16)}, {"Store", graph(7, 9, 3, 3)},
	})
	checkTyped(t, rwDir, false, []typedFixture{
		{"Readers", graph(68, 136, 69, 576)}, {"Mixed", graph(20, 30, 11, 21)}, {"Nested", graph(19, 29, 11, 21)},
		{"Setup", graph(1, 1, 1, 1)}, {"TryRead", graph(3, 3, 1, 1)}, {"TryWrite", graph(5, 5, 1, 1)},
	})
	checkTyped(t, rwDir, true, []typedFixture{
		{"Mixed", graph(52, 81, 30, 380)}, {"SharedField", graph(157, 331, 175, 16100)},
	})
}

func TestTypedLockers(t *testing.T) {
	checkTyped(t, rwDir, false, []typedFixture{
		{"LockerCalls", graph(13, 19, 7, 10)}, {"SharedReaders", graph(68, 136, 69, 576)},
		{"BoxedMutex", graph(14, 20, 7, 8)}, {"CapturedLockers", graph(13, 19, 7, 10)},
		{"DistinctLockers", graph(15, 24, 10, 20)},
	})
	checkTyped(t, rwDir, true, []typedFixture{
		{"LockerCalls", graph(33, 50, 18, 78)}, {"CapturedLockers", graph(51, 82, 32, 406)},
		{"DistinctLockers", graph(35, 60, 26, 252)},
	})
	checkTyped(t, "internal/compilertest/setuplock", false, []typedFixture{{"Fresh", graph(24, 50, 27, 80)}})
}

func TestTypedRWConditions(t *testing.T) {
	checkTyped(t, mutexDir, false, []typedFixture{
		{"RWCond", graph(2, 2, 1, 1)}, {"MixedCondLocks", graph(16, 23, 8, 11)},
		{"RWReady", graph(66, 122, 57, 326)}, {"ReaderReady", graph(42, 82, 41, 318)},
	})
	checkTyped(t, mutexDir, true, []typedFixture{
		{"MixedCondLocks", graph(63, 103, 41, 460)},
		{"RWReady", graph(157, 305, 149, 0)}, {"ReaderReady", graph(458, 1050, 593, 0)},
	})
}

func TestTypedTryLocks(t *testing.T) {
	const dir = "internal/compilertest/trylock"
	common := []typedFixture{
		{"Read", graph(68, 141, 74, 672)}, {"Windows", graph(51, 80, 30, 167)},
		{"FailedWrite", graph(26, 41, 16, 44)}, {"Join", graph(36, 57, 23, 66)},
	}
	checkTyped(t, dir, false, append(common,
		typedFixture{"TryShared", graph(31, 46, 17, 44)}, typedFixture{"TryWhileRead", graph(26, 39, 15, 38)},
	))
	checkTyped(t, dir, true, append(common,
		typedFixture{"TryShared", graph(47, 72, 27, 118)}, typedFixture{"TryWhileRead", graph(46, 71, 27, 141)},
	))
}

func TestTypedLanes(t *testing.T) {
	direct, callback := partitions(13, 25, 13, 25), partitions(13, 25, 13, 25)
	direct.lanes.RejectedSwap, callback.lanes.RejectedSwap = 0, 1
	checkTyped(t, "internal/compilertest/laneobserver", false, []typedFixture{
		{"Direct", direct},
		{"Callback", callback},
	})
	checkTyped(t, laneDir, false, []typedFixture{
		{"Two", partitions(8, 12, 5, 6)},
		{"Pairs", partitions(143, 264, 77, 132)},
		{"Shapes", partitions(63, 144, 35, 75)},
		{"Group", partitions(26, 54, 9, 12)},
		{"Collect", partitions(1124, 4000, 125, 280)},
		{"Callback", partitions(35, 60, 20, 30)},
		{"IndirectIndex", partitions(35, 60, 20, 30)},
		{"CopiedSlot", partitions(35, 60, 20, 30)},
		{"PeerIncrement", partitions(35, 60, 20, 30)},
		{"PeerPointer", partitions(24, 50, 14, 25)},
		{"PeerColumns", partitions(24, 50, 14, 25)},
		{"CallbackCollect", partitions(1124, 4000, 125, 280)},
		{"PeerWrite", machineChecks{replay: &fixtureargs.Replay{Schedules: []string{"0,0,0", "1,1.1,1"}}}},
		{"Records", partitions(143, 264, 77, 132)},
		{"InferredFields", partitions(15, 24, 9, 12)},
		{"InitialFields", partitions(8, 12, 8, 12)},
		{"LockedCollect", partitions(1124, 4000, 125, 280)},
		{"NestedLocks", partitions(23, 36, 13, 18)},
		{"FieldObserver", machineChecks{replay: &fixtureargs.Replay{Invariant: true, Schedules: []string{"0", "1,0"}}}},
		{"Offset", partitions(37, 53, 22, 28)},
		{"PeerOffset", partitions(47, 112, 25, 57)},
		{"PeerMixed", partitions(61, 123, 37, 73)},
	})
}

func TestTypedLaneChannels(t *testing.T) {
	checkTyped(t, laneDir, false, []typedFixture{
		{"Receive", partitions(39, 80, 23, 44)},
		{"Rendezvous", partitions(31, 56, 17, 30)},
		{"Select", partitions(79, 144, 41, 75)},
		{"CloseAfterSend", partitions(35, 70, 21, 39)},
		{"Send", partitions(124, 274, 73, 145)},
	})
}

func TestTypedLaneComparisons(t *testing.T) {
	compared := partitions(48, 126, 27, 63)
	compared.lanes.DropLiteral = true
	checkTyped(t, laneDir, false, []typedFixture{
		{"Compared", compared},
		{"ComparedLoop", partitions(48, 98, 27, 49)},
		{"HandoffPanic", machineChecks{replay: &fixtureargs.Replay{Schedules: []string{"2,1,1", "0,2,2,0", "0,1,2,2.1,1"}}}},
	})
}

func TestTypedChannels(t *testing.T) {
	const dir = "internal/compilertest/selectcase"
	checkTyped(t, dir, false, []typedFixture{
		{"DeferredOnly", graph(4, 5, 2, 2)}, {"DeferredHelper", graph(12, 18, 7, 11)},
		{"Alias", graph(6, 8, 3, 4)},
		{"Pair", graph(9, 12, 5, 8)},
		{"HelperChannels", graph(8, 12, 5, 6)},
		{"ChangingChannel", graph(3, 3, 1, 1)},
		{"Initial", graph(5, 5, 1, 1)},
		{"Closed", graph(4, 5, 2, 2)},
		{"LateChannel", graph(2, 2, 1, 1)},
		{"Deliver", graph(9, 12, 4, 6)},
		{"Drain", graph(20, 32, 13, 39)},
		{"Poll", graph(22, 35, 16, 28)},
		{"Signals", graph(18, 28, 11, 32)},
		{"SharedSelectClose", graph(7, 10, 4, 4)},
		{"Disabled", graph(4, 5, 2, 2)},
		{"Relay", graph(23, 44, 22, 152)},
	})
	checkTyped(t, dir, true, []typedFixture{
		{"DeferredOnly", graph(12, 18, 7, 10)}, {"DeferredHelper", graph(21, 33, 13, 53)},
		{"Alias", graph(11, 16, 6, 12)},
		{"SharedClose", graph(17, 25, 10, 20)},
		{"HelperChannels", graph(15, 24, 10, 20)},
		{"ChangingChannel", graph(5, 5, 1, 1)},
		{"SharedSend", graph(13, 19, 7, 18)},
		{"SharedSelectClose", graph(23, 38, 16, 56)},
		{"LateChannel", graph(3, 3, 1, 1)},
	})
	checkTyped(t, "examples/selectcase", false, []typedFixture{
		{"Stream", graph(22, 34, 13, 122)},
		{"QueuedResult", graph(20, 33, 16, 39)},
		{"JobResult", graph(18, 32, 16, 39)},
	})
}

func TestTypedAtomics(t *testing.T) {
	checkTyped(t, atomicDir, false, []typedFixture{
		{"Deferred", graph(28, 42, 15, 44)},
		{"ConditionalDefer", graph(6, 6, 2, 2)},
		{"ConditionalPhi", graph(6, 6, 2, 2)},
		{"ConditionalStores", graph(71, 132, 62, 344)},
		{"Compete", graph(31, 48, 19, 58)},
		{"Words", graph(14, 14, 1, 1)},
		{"Argument", graph(7, 8, 3, 3)},
		{"Repeated", graph(7, 7, 1, 1)},
	})
	checkTyped(t, atomicDir, true, []typedFixture{{"Compete", graph(31, 48, 19, 58)}})
}

func TestTypedWaitGroups(t *testing.T) {
	checkTyped(t, waitGroupDir, false, []typedFixture{
		{"Order", graph(7, 9, 3, 3)},
		{"Join", graph(20, 40, 21, 60)},
		{"Zero", graph(3, 3, 1, 1)},
		{"Retry", graph(37, 72, 36, 164)},
		{"Rearm", graph(6, 7, 2, 2)},
	})
}

func TestTypedConditions(t *testing.T) {
	checkTyped(t, mutexDir, false, []typedFixture{
		{"FreshLoop", graph(8, 12, 5, 6)},
		{"LoopWaiters", graph(159, 376, 218, 7974)},
		{"LockerWait", graph(9, 13, 5, 6)},
		{"FieldLockerWait", graph(33, 66, 34, 156)},
		{"Distinct", graph(38, 77, 40, 168)},
		{"FieldWait", graph(33, 66, 34, 156)},
		{"FieldNoise", graph(38, 77, 40, 168)},
		{"Drain", graph(19, 28, 10, 26)},
		{"CondGap", graph(20, 28, 9, 10)},
		{"SignalGap", graph(16, 23, 8, 9)},
		{"Signals", graph(52, 98, 47, 280)},
		{"Broadcast", graph(33, 66, 34, 156)},
		{"Recheck", graph(17, 25, 9, 14)},
		{"MethodWait", graph(12, 17, 6, 7)},
		{"SelectWait", graph(16, 22, 7, 8)},
	})
	checkTyped(t, mutexDir, true, []typedFixture{
		{"FreshLoop", graph(15, 24, 10, 20)},
		{"LoopWaiters", graph(439, 924, 486, 0)},
		{"LockerWait", graph(63, 103, 41, 340)},
		{"FieldLockerWait", graph(349, 770, 422, 0)},
		{"Distinct", graph(107, 225, 119, 0)},
		{"FieldWait", graph(210, 438, 229, 0)},
		{"Drain", graph(106, 130, 25, 0)},
		{"CondGap", graph(25, 35, 11, 12)},
		{"SignalGap", graph(29, 41, 13, 14)},
		{"Signals", graph(132, 230, 99, 0)},
		{"Broadcast", graph(104, 187, 84, 0)},
		{"Recheck", graph(41, 62, 22, 85)},
		{"MethodWait", graph(30, 42, 13, 14)},
		{"SelectWait", graph(56, 82, 27, 128)},
	})
}

func TestTypedHolderScope(t *testing.T) {
	pkg := loadTestPackage(t, modelDir)
	for _, fn := range []*ssa.Function{
		fixtureSetup(t, pkg.Func("TestNativeNamedPanic"), ""),
		fixtureSetup(t, pkg.Func("TestLitmus"), "default then close"),
		fixtureSetup(t, pkg.Func("TestLanesIndexUses"), "slot by pointer"),
		fixtureSetup(t, pkg.Func("TestLanesIndexUses"), "slot by slice"),
		fixtureSetup(t, pkg.Func("TestLanesIndexUses"), "slot by struct"),
		fixtureSetup(t, pkg.Func("TestLaneKept"), "half"),
		fixtureSetup(t, pkg.Func("TestLaneKept"), "result by pointer"),
		fixtureSetup(t, pkg.Func("TestLaneKept"), "largest in memory"),
		fixtureSetup(t, pkg.Func("TestWriterMutexWindows"), "TryLock"),
	} {
		if _, err := snapshotSource(fn, false); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"fusedSend", "queuedWriters", "fusedDeferredUnlock", "fusedReadUnlock"} {
		t.Run(name, func(t *testing.T) {
			fn := pkg.Func(name)
			cfg, err := typedSettings(fn)
			if err != nil || !cfg.Locks.Holders {
				t.Fatalf("expected package lock order, got %v", err)
			}
			if _, err := cfg.Machine(fn); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestTypedMutex(t *testing.T) {
	checkTyped(t, mutexDir, true, []typedFixture{{"TryDeferred", graph(16, 24, 9, 14)}})
	checkTyped(t, mutexDir, false, []typedFixture{
		{"Try", graph(3, 3, 1, 1)},
		{"TryDeferred", graph(16, 24, 9, 14)},
		{"NestedReleases", graph(17, 24, 8, 9)},
		{"MethodCounter", graph(53, 99, 47, 168)},
		{"LoopCounter", graph(53, 99, 47, 168)},
		{"Counter", graph(53, 99, 47, 168)},
		{"Reset", graph(59, 139, 83, 630)},
		{"Deferred", graph(30, 44, 17, 40)},
		{"Split", graph(6, 6, 2, 2)},
	})
}

func TestTypedTimers(t *testing.T) {
	checkTyped(t, clockDir, false, []typedFixture{
		{"After", graph(61, 101, 43, 92)}, {"RepeatedAfter", graph(6, 6, 1, 1)}, {"Pending", graph(68, 110, 45, 139)},
		{"Dropped", graph(32, 58, 28, 50)}, {"DelayedReceive", graph(6, 7, 2, 2)}, {"Controlled", graph(48, 70, 24, 39)},
		{"QuietReset", graph(15, 18, 6, 6)}, {"ReadThenReset", graph(21, 28, 10, 11)}, {"Ticking", graph(146, 210, 71, 142)}, {"Longest", graph(3, 3, 1, 1)},
	})
	checkTyped(t, clockDir, true, []typedFixture{
		{"After", graph(148, 257, 115, 1218)}, {"Pending", graph(151, 256, 111, 1937)}, {"Controlled", graph(125, 209, 88, 1992)},
		{"QuietReset", graph(17, 21, 7, 9)}, {"ReadThenReset", graph(59, 101, 45, 252)}, {"Ticking", graph(414, 674, 274, 9942)},
	})
	rejectTyped(t, clockDir, "Escapes", "DroppedLoop", "Rebound", "Overlap", "InvalidTicker", "InvalidReset")
}

func TestTypedTime(t *testing.T) {
	checkTyped(t, clockDir, false, []typedFixture{{"Elapsed", graph(28, 36, 12, 14)}, {"Extremes", graph(2, 2, 1, 1)}, {"Stamp", graph(12, 18, 7, 10)}})
	checkTyped(t, clockDir, true, []typedFixture{{"Stamp", graph(32, 52, 21, 126)}})
}

func TestTypedSleep(t *testing.T) {
	checkTyped(t, clockDir, false, []typedFixture{
		{"Sleepers", graph(67, 86, 27, 32)}, {"Saturate", graph(6, 6, 1, 1)},
		{"Variable", machineChecks{graph: graphCheck(64, 104, 44, 124, 6)}},
	})
	checkTyped(t, clockDir, true, []typedFixture{{"Variable", machineChecks{graph: graphCheck(166, 288, 129, 3506, 10)}}})
	checkTyped(t, "examples/mailbox", false, []typedFixture{{"Timed", graph(142, 308, 168, 3972)}})
}

func TestTypedLaneOperands(t *testing.T) {
	pkg := loadTestPackage(t, modelDir)
	owner := pkg.Func("TestOperandOrderLanes")
	for _, row := range []string{"first", "changed"} {
		fn := fixtureSetup(t, owner, row)
		cfg, err := typedSettings(fn)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := cfg.Machine(fn); err == nil {
			t.Fatalf("accepted unsafe lane operand in %s", row)
		}
	}
}

func TestTypedLaneGraphs(t *testing.T) {
	runModelProbes(t, []modelProbe{
		{"OperandOrder", "TestOperandOrderLanes", "own", partitions(143, 352, 81, 184)},
		{"IndependentEntry", "TestIndependentEntry", "", partitions(26, 54, 9, 12)},
		{"Inferred", "inferIndependentLanes", "", partitions(8, 12, 5, 6)},
		{"PeerPointer", "TestLaneOther", "pointer", partitions(8, 12, 6, 8)},
		{"PeerIndex", "TestLaneOther", "index", partitions(8, 12, 6, 8)},
	})
}

func TestTypedChannelHistory(t *testing.T) {
	runModelProbes(t, []modelProbe{{"History", "TestChannelWaitHistory", "", snapshotProbe("ChannelHistory")}})
}

func TestTypedLaneReaders(t *testing.T) {
	var tests []modelProbe
	for _, row := range []string{"slot", "slot by plain number", "slot after a check", "other slot", "other slot by remainder", "slot by slice", "slot by pointer", "slot by struct"} {
		tests = append(tests, modelProbe{row, "TestLanesIndexUses", row, partitions(18, 28, 10, 14)})
	}
	for _, row := range []string{"constant", "remainder", "last"} {
		tests = append(tests, modelProbe{row, "TestLanesIndexUses", row, machineChecks{replay: &fixtureargs.Replay{Schedules: []string{"1,1,1"}}}})
	}
	runModelProbes(t, tests)
}

func TestTypedLaneFolds(t *testing.T) {
	var tests []modelProbe
	for _, name := range []string{"sum", "sum in a function", "both", "count", "any", "largest", "largest in memory"} {
		checks := partitions(155, 370, 90, 195)
		switch name {
		case "any", "largest":
			checks = partitions(154, 369, 89, 194)
		case "largest in memory":
			checks = partitions(165, 379, 95, 199)
		}
		tests = append(tests, modelProbe{name, "TestLaneKept", name, checks})
	}
	for _, name := range []string{"difference", "half", "skipped slot", "digits in memory", "flag of a position", "count at a position"} {
		tests = append(tests, modelProbe{name, "TestLaneKept", name, machineChecks{replay: &fixtureargs.Replay{
			Schedules: []string{"0,0.1,1,1,1,2,2,0,2"},
		}}})
	}
	runModelProbes(t, tests)
}
