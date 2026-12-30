package schedtest

import (
	_ "embed"
	"errors"
	"fmt"
	"go/ast"
	"go/format"
	"go/importer"
	"go/parser"
	"go/scanner"
	"go/token"
	"go/types"
	"path/filepath"
	"testing"

	"github.com/loov/schedtest/internal/compiler"
	"github.com/loov/schedtest/internal/fixturetest/fixtureargs"
	"github.com/loov/schedtest/internal/gosource"
	"github.com/loov/schedtest/internal/typed"
	"golang.org/x/tools/go/ssa"
)

type typedFixture struct {
	name   string
	checks machineChecks
}

func TestTypedRace(t *testing.T) {
	checkTyped(t, "examples/race", false, []typedFixture{{"PageHits", graph(1120, 2804, 1688, 0)}})
}

const setupHelperDir = "internal/compilertest/setuphelper"

const setupCallbackDir = "internal/compilertest/setupcallback"

func TestTypedValueMethods(t *testing.T) {
	for _, shared := range []bool{false, true} {
		closure := graph(4, 5, 2, 2)
		if shared {
			closure = graph(8, 9, 2, 2)
		}
		checkTyped(t, structDir, shared, []typedFixture{
			{"DirectInterface", graph(4, 5, 2, 2)},
			{"DirectForward", graph(6, 7, 2, 2)},
			{"ClosureForward", closure},
			{"HelperReceiver", graph(10, 11, 2, 2)},
			{"InterfaceCall", graph(10, 13, 4, 4)},
			{"BranchReceiver", graph(9, 11, 3, 3)},
			{"BranchCopies", graph(12, 15, 4, 4)},
			{"ThreeReceivers", graph(8, 10, 3, 3)},
			{"FiveReceivers", graph(17, 26, 10, 10)},
			{"ForwardReceiver", graph(12, 15, 4, 4)},
		})
	}
}

func TestTypedClosureResults(t *testing.T) {
	rejectTyped(t, structDir, "nilClosureResult", "ReplaceView", "RedirectPointer")
	checkTyped(t, structDir, false, []typedFixture{{"CounterPair", graph(10, 11, 2, 2)}, {"ViewCallbacks", graph(60, 122, 64, 280)}})
	checkTyped(t, structDir, true, []typedFixture{{"CounterPair", graph(38, 39, 2, 2)}, {"ViewCallbacks", graph(1359, 2720, 1363, 0)}})
}

func TestTypedLocalCaptures(t *testing.T) {
	checkTyped(t, structDir, false, []typedFixture{{"RepeatedLocalClosures", graph(6, 7, 2, 2)}, {"LocalClosures", graph(51, 104, 55, 280)}})
	checkTyped(t, structDir, true, []typedFixture{{"RepeatedLocalClosures", graph(63, 64, 2, 2)}, {"LocalClosures", graph(2044, 4090, 2048, 0)}})
	rejectTyped(t, structDir, "LateLocalPointer", "ReplaceLocalView", "RedirectLocalPointer")
}

func TestTypedSelectedCallbacks(t *testing.T) {
	for _, shared := range []bool{false, true} {
		checkTyped(t, "internal/compilertest/fixed", shared, []typedFixture{{"SelectCall", graph(5, 7, 3, 3)}})
	}
	checkTyped(t, structDir, false, []typedFixture{
		{"SelectedCallback", graph(4, 5, 2, 2)},
		{"ThreeCallbacks", graph(8, 10, 3, 3)},
		{"WrappedCallback", graph(8, 9, 2, 2)},
		{"SwitchClosure", graph(8, 9, 2, 2)},
	})
	checkTyped(t, structDir, true, []typedFixture{
		{"SelectedCallback", graph(10, 11, 2, 2)},
		{"ThreeCallbacks", graph(14, 16, 3, 3)},
		{"WrappedCallback", graph(46, 47, 2, 2)},
		{"SwitchClosure", graph(22, 23, 2, 2)},
	})
}

func TestTypedSetupCallbacks(t *testing.T) {
	checkTyped(t, setupCallbackDir, false, []typedFixture{
		{"Distinct", graph(8, 27, 20, 72)},
		{"PollTwice", graph(4, 7, 4, 4)},
		{"PollReady", graph(4, 5, 2, 2)},
		{"Loop", graph(8, 24, 17, 54)}, {"Pause", graph(4, 5, 2, 2)},
		{"Captured", graph(2, 5, 4, 4)}, {"CapturedLoop", graph(8, 21, 14, 36)},
	})
	checkTyped(t, setupCallbackDir, true, []typedFixture{
		{"Distinct", graph(15, 44, 30, 240)},
		{"PollTwice", graph(7, 10, 4, 4)},
		{"PollReady", graph(7, 8, 2, 2)},
	})
}

const setupCaseDir = "internal/compilertest/setupcase"

func TestTypedSetupBindings(t *testing.T) {
	checkTyped(t, setupCaseDir, false, []typedFixture{
		{"Bindings", graph(15, 32, 18, 24)},
		{"DistinctViews", graph(3, 4, 2, 2)},
		{"Width", graph(1, 1, 1, 1)},
	})
}

func TestTypedSetupHelpers(t *testing.T) {
	checkTyped(t, setupHelperDir, false, []typedFixture{
		{"Modes", graph(21, 32, 13, 31)},
		{"Branch", graph(1, 1, 1, 1)},
		{"Distinct", graph(8, 12, 5, 6)},
		{"PartialAlias", graph(7, 12, 6, 6)},
		{"Constructors", graph(8, 12, 5, 6)},
		{"Shared", graph(8, 12, 5, 6)},
		{"ReturnedArgument", graph(8, 12, 5, 6)},
	})
	checkTyped(t, setupHelperDir, true, []typedFixture{{"Modes", graph(31, 50, 21, 111)}})
}

const choicesDir = "internal/compilertest/progress"

func TestTypedChoices(t *testing.T) {
	checkTyped(t, "internal/compilertest/fixed", false, []typedFixture{{"Extrema", graph(5, 6, 3, 3)}})
	checkTyped(t, choicesDir, false, []typedFixture{
		{"computed", graph(4, 6, 3, 3)},
		{"mutableNames", graph(2, 2, 1, 1)},
		{"partialNames", graph(2, 2, 1, 1)},
		{"computedNames", graph(3, 3, 1, 1)},
		{"helperOptions", graph(4, 5, 2, 2)},
		{"snapshotOptions", graph(4, 7, 4, 4)},
		{"sharedOptions", graph(15, 40, 26, 320)},
		{"arrayOptions", graph(5, 7, 4, 4)},
		{"copyOptions", graph(3, 4, 2, 2)},
		{"arrayAcrossPause", graph(5, 6, 2, 2)},
		{"dynamicOptions", graph(5, 8, 5, 5)},
	})
	rejectTyped(t, choicesDir, "maybeEmpty", "emptyNames", "manyNames")
}

const rwDir = "internal/compilertest/rwmutex"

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

const waitGroupDir = "internal/compilertest/waitgroup"

func TestTypedWaitGroups(t *testing.T) {
	checkTyped(t, waitGroupDir, false, []typedFixture{
		{"Order", graph(7, 9, 3, 3)},
		{"Join", graph(20, 40, 21, 60)},
		{"Zero", graph(3, 3, 1, 1)},
		{"Retry", graph(37, 72, 36, 164)},
		{"Rearm", graph(6, 7, 2, 2)},
	})
}
func TestTypedGlobals(t *testing.T) {
	checkTyped(t, "internal/compilertest/setupglobal", false, []typedFixture{
		{"Push", graph(3, 3, 1, 1)},
		{"Declared", graph(10, 17, 8, 9)},
		{"Reset", graph(3, 3, 2, 2)},
		{"Relay", graph(11, 20, 10, 10)},
		{"Lanes", graph(3, 4, 2, 2)},
		{"ActorOnly", graph(2, 48, 47, 47)},
		{"Before", graph(2, 48, 47, 47)},
		{"HelperOnly", graph(9, 198, 190, 283)},
	})
	checkTyped(t, "internal/compilertest/setupglobal", true, []typedFixture{{"Push", graph(19, 19, 1, 1)}})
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

func TestTypedUnusedCallback(t *testing.T) {
	checkTyped(t, modelDir, false, []typedFixture{{"unusedLogCallback", graph(1, 1, 1, 1)}})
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
		cfg, err := typedSettings(fn, false)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := cfg.Machine(fn); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"fusedSend", "queuedWriters", "fusedDeferredUnlock", "fusedReadUnlock"} {
		t.Run(name, func(t *testing.T) {
			fn := pkg.Func(name)
			cfg, err := typedSettings(fn, false)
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

func TestTypedLedger(t *testing.T) {
	checkTyped(t, "examples/ledger", false, []typedFixture{{"Payments", graph(40, 68, 31, 80)}, {"Declined", graph(3, 3, 2, 2)}})
	checkTyped(t, "examples/ledger", true, []typedFixture{{"Declined", graph(19, 19, 2, 2)}})
}

const effectsDir = "internal/compilertest/effects"

const readerOwnerDir = "internal/compilertest/readerowner"

func TestTypedReaderOwners(t *testing.T) {
	checkTyped(t, readerOwnerDir, false, []typedFixture{
		{"Grouped", graph(55, 122, 68, 492)},
		{"Stranded", graph(51, 114, 64, 448)},
		{"Nested", graph(15, 27, 13, 22)},
		{"Gap", graph(26, 43, 18, 86)},
		{"Store", graph(9, 12, 4, 4)},
	})
}

func TestTypedOptionalPointers(t *testing.T) {
	checkTyped(t, effectsDir, true, []typedFixture{
		{"runtimePointer", graph(4, 5, 2, 2)},
		{"runtimePointerRead", graph(6, 7, 2, 2)},
		{"runtimePointerEntry", graph(5, 6, 2, 2)},
	})
	rejectTyped(t, structDir, "DistinctSlotTargets")
}

func TestTypedAliases(t *testing.T) {
	checkTyped(t, structDir, false, []typedFixture{
		{"Escape", graph(2, 2, 1, 1)}, {"EscapeElementArg", graph(1, 1, 1, 1)},
		{"PointerResult", graph(10, 11, 4, 4)}, {"BorrowCell", graph(8, 9, 2, 2)},
		{"ReturnClosure", graph(2, 2, 1, 1)},
	})
	checkTyped(t, structDir, true, []typedFixture{
		{"Escape", graph(8, 8, 1, 1)}, {"EscapeElementArg", graph(4, 4, 1, 1)},
		{"PointerResult", graph(26, 36, 13, 28)}, {"BorrowCell", graph(36, 37, 2, 2)},
		{"ReturnClosure", graph(5, 5, 1, 1)},
	})
	rejectTyped(t, structDir, "NilElementResult", "RepeatedCell")
}

func TestTypedPointerSlots(t *testing.T) {
	// Only this actor can read its pointer slots. Dropping them at
	// exit merges the two terminal states for the two private targets.
	private := func(states, steps, runs int) machineChecks {
		return machineChecks{graph: graphCheck(states, steps, runs, runs, 1)}
	}
	cleared := machineChecks{graph: &fixtureargs.Graph{Paths: 2, Panics: 1}}
	checkTyped(t, structDir, false, []typedFixture{
		{"ClearSlot", cleared},
		{"PublishTuple", private(6, 7, 2)},
		{"PublishScalar", graph(2, 2, 1, 1)},
		{"PublishBorrow", private(4, 5, 2)},
		{"SetupGetter", graph(3, 3, 1, 1)},
		{"MixedBorrow", graph(5, 5, 2, 2)},
		{"PublishDepth", private(7, 10, 4)},
	})
	checkTyped(t, structDir, true, []typedFixture{
		{"ClearSlot", cleared},
		{"PublishTuple", private(29, 30, 2)},
		{"PublishScalar", graph(8, 8, 1, 1)},
		{"PublishBorrow", private(20, 21, 2)},
		{"SetupGetter", graph(11, 11, 1, 1)},
		{"MixedBorrow", graph(20, 20, 2, 2)},
		{"PublishDepth", private(22, 25, 4)},
	})
}

func TestTypedAddressResults(t *testing.T) {
	checkTyped(t, structDir, false, []typedFixture{
		{"FreshCells", graph(8, 9, 2, 2)},
		{"PublishCell", graph(19, 28, 11, 20)},
		{"PublishReturned", graph(19, 28, 11, 20)},
		{"CellPair", graph(6, 9, 4, 4)},
		{"ReturnPair", graph(12, 13, 4, 4)},
		{"StackDiscardTuple", graph(7, 7, 1, 1)},
		{"DifferentBackings", graph(3, 3, 2, 2)},
		{"FrameAddresses", graph(7, 9, 4, 4)},
		{"StackFixedRoots", graph(27, 52, 26, 56)},
		{"StackPrivateCallers", graph(7, 7, 1, 1)},
		{"StackTreePrivate", graph(3, 3, 1, 1)},
		{"ForwardTreeRoot", graph(18, 18, 1, 1)},
		{"PointerDepth", graph(112, 116, 15, 15)},
		{"PointerResults", graph(32, 38, 10, 10)},
		{"SilentRoot", graph(6, 7, 3, 3)},
	})
	checkTyped(t, structDir, true, []typedFixture{
		{"FreshCells", graph(20, 21, 2, 2)},
		{"PublishCell", graph(115, 202, 89, 12870)},
		{"PublishReturned", graph(104, 182, 80, 12870)},
		{"CellPair", graph(23, 26, 4, 4)},
		{"ReturnPair", graph(60, 61, 4, 4)},
		{"StackDiscardTuple", graph(23, 23, 1, 1)},
		{"DifferentBackings", graph(7, 7, 2, 2)},
		{"FrameAddresses", graph(25, 27, 4, 4)},
		{"StackFixedRoots", graph(782, 1540, 783, 0)}, // 775,200 schedules
		{"StackPrivateCallers", graph(23, 23, 1, 1)},
		{"StackTreePrivate", graph(9, 9, 1, 1)},
		{"ForwardTreeRoot", graph(67, 67, 1, 1)},
		{"PointerDepth", graph(1300, 1595, 340, 12341)},
		{"PointerResults", graph(213, 304, 100, 2600)},
		{"SilentRoot", graph(43, 55, 17, 45)},
	})
}

func TestTypedElementArguments(t *testing.T) {
	checkTyped(t, structDir, false, []typedFixture{{"PrivateSlots", graph(8, 12, 5, 6)}, {"ElementCopy", graph(5, 5, 2, 2)}, {"ElementView", graph(5, 5, 2, 2)}, {"ElementResult", graph(6, 6, 2, 2)}, {"ElementArg", graph(12, 13, 4, 4)}, {"ArrayArg", graph(3, 3, 2, 2)}, {"ArraySites", graph(4, 4, 1, 1)}})
	checkTyped(t, structDir, true, []typedFixture{{"ArrayArg", graph(9, 9, 2, 2)}, {"ArraySites", graph(17, 17, 1, 1)}})
	rejectTyped(t, structDir, "RebindCopy")
}

func TestTypedRecords(t *testing.T) {
	checkTyped(t, structDir, false, []typedFixture{{"LocalRecords", graph(4, 4, 1, 1)}, {"Results", graph(11, 11, 2, 2)}, {"Nested", graph(38, 52, 15, 16)}})
	checkTyped(t, structDir, true, []typedFixture{{"LocalRecords", graph(9, 9, 1, 1)}, {"Results", graph(23, 23, 2, 2)}, {"Nested", graph(86, 116, 31, 32)}})
	checkTyped(t, structDir, false, []typedFixture{{"IndexedFields", graph(5, 5, 2, 2)}, {"DeferredFields", graph(5, 5, 2, 2)}})
	checkTyped(t, structDir, true, []typedFixture{{"IndexedFields", graph(11, 11, 2, 2)}, {"DeferredFields", graph(23, 23, 2, 2)}})
}

func TestTypedMatrix(t *testing.T) {
	checkTyped(t, sliceDir, false, []typedFixture{{"MatrixCopy", graph(7, 7, 2, 2)}})
	checkTyped(t, sliceDir, true, []typedFixture{{"MatrixCopy", graph(19, 19, 2, 2)}})
}

const clockDir = "internal/compilertest/clock"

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

func TestTypedTransfer(t *testing.T) {
	checkTyped(t, "examples/rowbuffer", false, []typedFixture{{"transferFixed", graph(1387, 4332, 2946, 0)}, {"Transfer", graph(1387, 4332, 2946, 0)}})
}

func TestTypedHistogram(t *testing.T) {
	checkTyped(t, "examples/indexed", false, []typedFixture{{"Latency", graph(1014, 2994, 1990, 0)}})
}

func TestTypedPublishedArrays(t *testing.T) {
	checkTyped(t, structDir, false, []typedFixture{
		{"PublishRecover", graph(2, 2, 1, 1)},
		{"PublishCleanup", graph(2, 2, 1, 1)},
		{"StackRoots", graph(40, 64, 26, 70)},
		{"ReturnMoved", graph(23, 36, 14, 20)},
		{"StackSwapRoots", graph(40, 64, 26, 70)},
		{"StackMixed", graph(40, 64, 26, 70)},
		{"DeepTreeRoots", graph(34, 34, 1, 1)},
		{"StackLastOwner", graph(12, 16, 6, 6)},
		{"StackResult", graph(60, 100, 42, 252)},
		{"StackTreeRoots", graph(84, 144, 62, 924)},
		{"StackPointerCallers", graph(112, 196, 86, 3432)},
		{"StackTupleCallers", graph(112, 196, 86, 3432)},
	})
	// In shared mode, walk the graph once per state. StackSwapRoots
	// alone has over two billion schedules.
	checkTyped(t, structDir, true, []typedFixture{
		{"PublishRecover", graph(4, 4, 1, 1)},
		{"PublishCleanup", graph(6, 6, 1, 1)},
		{"DeepTreeRoots", graph(136, 136, 1, 1)},
		{"ReturnMoved", graph(134, 240, 107, 0)},
		{"StackLastOwner", graph(249, 456, 209, 0)},
		{"StackMixed", graph(399, 744, 347, 0)},
		{"StackPointerCallers", graph(1065, 2040, 977, 0)},
		{"StackResult", graph(519, 976, 459, 0)},
		{"StackRoots", graph(249, 456, 209, 0)},
		{"StackSwapRoots", graph(519, 976, 459, 0)},
		{"StackTreeRoots", graph(1024, 1960, 938, 0)},
		{"StackTupleCallers", graph(1359, 2616, 1259, 0)},
	})
}

func TestTypedSliceHeaders(t *testing.T) {
	rejectTyped(t, "internal/compilertest/indexmem", "ClearSharedPointer")
	checkTyped(t, sliceDir, false, []typedFixture{{"Rebind", graph(75, 112, 47, 80)}})
	checkTyped(t, sliceDir, true, []typedFixture{{"Rebind", graph(5266, 9100, 3932, 0)}})
	for _, shared := range []bool{false, true} {
		bad := machineChecks{graph: &fixtureargs.Graph{Paths: 2, Panics: 1}}
		checkTyped(t, structDir, shared, []typedFixture{{"BadReboundIndex", bad}})
		checkTyped(t, "internal/compilertest/indexmem", shared, []typedFixture{
			{"MakeBounds", machineChecks{graph: &fixtureargs.Graph{Paths: 4, Panics: 2}}},
			{"RangeBounds", machineChecks{graph: &fixtureargs.Graph{Paths: 6, Panics: 4}}},
			{"UnsignedBound", bad},
		})
	}
	const dir = "internal/compilertest/indexmem"
	checkTyped(t, dir, true, []typedFixture{
		{"Replace", graph(49, 77, 31, 210)},
		{"Shift", graph(49, 77, 31, 210)},
		{"Returned", graph(78, 132, 58, 825)},
	})
	checkTyped(t, dir, false, []typedFixture{{"Returned", graph(13, 19, 8, 9)}})
}

func TestTypedGrowth(t *testing.T) {
	checkTyped(t, structDir, false, []typedFixture{{"ReturnElement", graph(3, 4, 2, 2)}, {"RebindElement", graph(8, 8, 3, 3)}})
	checkTyped(t, structDir, true, []typedFixture{{"ReturnElement", graph(11, 12, 2, 2)}, {"RebindElement", graph(71, 109, 42, 715)}})
	checkTyped(t, sliceDir, false, []typedFixture{
		{"Overlap", graph(7, 7, 2, 2)}, {"Chain", graph(3, 3, 1, 1)},
		{"Publish", graph(63, 84, 33, 80)},
		{"Replace", graph(83, 132, 57, 280)},
		{"Fork", graph(8, 8, 3, 3)},
		{"Exchange", graph(405, 728, 353, 2240)}, {"Boundary", graph(14, 18, 6, 6)},
		{"Grow", graph(75, 120, 53, 280)}, {"Capture", graph(74, 120, 53, 280)},
		{"Identity", graph(5, 5, 2, 2)},
	})
	checkTyped(t, sliceDir, true, []typedFixture{
		{"Overlap", graph(39, 39, 2, 2)}, {"Chain", graph(20, 20, 1, 1)},
		{"Publish", graph(3681, 6372, 2765, 0)},
		{"Replace", graph(1340, 2330, 1013, 0)},
		{"Fork", graph(30, 30, 3, 3)},
		{"Exchange", graph(14158, 34001, 19900, 0)}, {"Boundary", graph(224, 388, 168, 0)},
		{"Grow", graph(1935, 3380, 1487, 0)}, {"Capture", graph(2803, 5102, 2335, 0)},
		{"Identity", graph(17, 17, 2, 2)},
	})
}

func TestTypedLinkedRecords(t *testing.T) {
	rejectTyped(t, sliceDir, "MapField", "EscapeField")
	checkTyped(t, sliceDir, false, []typedFixture{
		{"Recursive", graph(94, 148, 61, 280)},
		{"Diamond", graph(4, 4, 1, 1)},
		{"Bulk", graph(4, 4, 1, 1)},
		{"ForgetLinks", graph(5, 6, 2, 2)},
		{"Relay", graph(89, 144, 61, 280)},
		{"Deep", graph(4, 4, 1, 1)},
		{"Mutual", graph(15, 24, 10, 20)},
		{"Push", graph(151, 200, 73, 280)},
		{"Drop", graph(3, 3, 1, 1)},
		{"Pop", graph(91, 170, 89, 408)},
		{"SaveField", graph(2, 2, 1, 1)},
	})
	checkTyped(t, sliceDir, true, []typedFixture{
		{"Recursive", graph(1534, 2816, 1301, 0)},
		{"Diamond", graph(23, 23, 1, 1)},
		{"Bulk", graph(27, 27, 1, 1)},
		{"ForgetLinks", graph(23, 24, 2, 2)},
		{"Relay", graph(1989, 3748, 1772, 0)},
		{"Deep", graph(19, 19, 1, 1)},
		{"Mutual", graph(143, 264, 122, 0)},
		{"Push", graph(3182, 5478, 2369, 0)},
		{"Drop", graph(8, 8, 1, 1)},
		{"Pop", graph(1287, 2880, 1609, 0)},
		{"SaveField", graph(4, 4, 1, 1)},
	})
}

func TestTypedArrays(t *testing.T) {
	rejectTyped(t, sliceDir, "ClearObservedSlot")
	checkTyped(t, sliceDir, false, []typedFixture{{"Setup", graph(2, 2, 1, 1)}, {"Links", graph(94, 148, 61, 280)}, {"Wide", graph(8, 12, 5, 6)}})
	checkTyped(t, sliceDir, true, []typedFixture{{"Setup", graph(13, 13, 1, 1)}, {"Links", graph(1218, 2204, 1005, 0)}, {"Wide", graph(29, 49, 21, 126)}})
	checkTyped(t, sliceDir, false, []typedFixture{
		{"SparseAlias", graph(5, 5, 2, 2)}, {"Direct", graph(5, 5, 2, 2)}, {"Offset", graph(3, 3, 1, 1)},
		{"SetupLoop", graph(1, 1, 1, 1)},
		{"AppendPair", graph(7, 7, 4, 4)},
		{"Reassign", graph(1, 1, 1, 1)},
		{"Reinitialize", graph(1, 1, 1, 1)}, {"Observe", graph(3, 4, 2, 2)},
	})
	checkTyped(t, sliceDir, true, []typedFixture{{"Direct", graph(11, 11, 2, 2)}, {"Reassign", graph(4, 4, 1, 1)}})
}

func TestTypedLoops(t *testing.T) {
	// Reading a slice can add two shared accesses per iteration.
	long := graph(2, 2, 1, 1)
	long.graph.CrosscheckSteps = 8192
	checkTyped(t, loopDir, false, []typedFixture{
		{"capturedGroup", graph(8, 12, 5, 6)},
		{"capturedHelper", graph(2, 3, 2, 2)},
		{"integralConstants", graph(2, 3, 2, 2)},
		{"namedWords", graph(5, 5, 2, 2)},
		{"operandOrder", graph(2, 2, 1, 1)},
		{"arithmetic", graph(3, 3, 1, 1)},
		{"writeHelper", graph(1, 1, 1, 1)},
		{"paired", graph(15, 24, 10, 20)},
		{"updates", graph(71, 118, 52, 140)},
		{"capturedBound", graph(4, 4, 3, 3)},
		{"branch", graph(11, 13, 3, 3)},
		{"reset", graph(6, 7, 2, 2)},
		{"narrow", long},
		{"wraps", long},
		{"pointer", long},
		{"slice", long},
		{"nested", long},
		{"word", long},
		{"helper", long},
	})
}

func TestTypedContinuations(t *testing.T) {
	checkTyped(t, structDir, false, []typedFixture{
		{"Callback", graph(6, 7, 2, 2)},
		{"CallbackSites", graph(5, 5, 1, 1)},
		{"InterleavedClosures", graph(2, 2, 1, 1)},
		{"ActorCapture", graph(8, 9, 2, 2)},
		{"Loop", graph(3, 3, 1, 1)},
		{"BranchCalls", graph(101, 164, 67, 428)},
		{"Repeat", graph(3, 3, 1, 1)},
		{"StackWrite", graph(10, 13, 5, 5)},
		{"SharedReturns", graph(35, 35, 8, 8)},
		{"StackTreeChoice", graph(47, 68, 25, 27)},
		{"StackCallers", graph(57, 97, 44, 110)},
		{"ActorEntries", graph(17, 33, 17, 30)},
		{"BranchLoop", graph(10, 13, 4, 4)},
		{"FramedCalls", graph(29, 36, 8, 8)},
		{"LocalOutput", graph(2, 2, 1, 1)},
		{"Records", graph(11, 14, 4, 4)}, {"RecordLoop", graph(3, 3, 1, 1)}, {"RecordClosure", graph(4, 5, 2, 2)},
		{"CatchDivision", graph(5, 6, 2, 2)},
		{"Ignored", graph(19, 25, 7, 8)},
		{"GuardedTree", graph(13, 15, 3, 3)},
		{"Recursion", graph(61, 75, 15, 15)},
		{"Trees", graph(5, 5, 1, 1)},
		{"DeepTree", graph(66, 66, 1, 1)},
		{"Multi", graph(20, 23, 4, 4)},
		{"Mutual", graph(1, 1, 1, 1)},
		{"DeepSum", graph(18, 18, 1, 1)},
		{"SwapDepths", graph(5, 5, 1, 1)},
		{"GuardPrefix", graph(3, 3, 1, 1)},
		{"ReturnGuard", graph(3, 3, 1, 1)},
	})
}

func TestTypedSharedMemory(t *testing.T) {
	checkTyped(t, loopDir, true, []typedFixture{{"capturedHelper", graph(6, 7, 2, 2)}, {"operandOrder", graph(7, 7, 1, 1)}, {"paired", graph(47, 64, 18, 36)}, {"capturedBound", graph(16, 16, 3, 3)}})
	checkTyped(t, structDir, true, []typedFixture{{"ActorCapture", graph(34, 35, 2, 2)}, {"StackWrite", graph(18, 27, 11, 21)}, {"CatchDivision", graph(9, 10, 2, 2)}})
}

func checkTyped(t *testing.T, dir string, shared bool, fixtures []typedFixture) {
	pkg := loadTestPackage(t, dir)
	files := map[string]string{}
	var d fixtureDriver
	var roots []*ssa.Function
	ids := make([][]string, len(fixtures))
	for i, tc := range fixtures {
		fn := pkg.Func(tc.name)
		prefix := fmt.Sprintf("typed%d_", i)
		cfg, err := typedSettings(fn, shared)
		if err != nil {
			t.Fatal(err)
		}
		code, err := cfg.Compile(fn, prefix+"worldSSA")
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		checkStandalone(t, fn, code)
		src, err := cfg.Machine(fn)
		if err != nil {
			t.Fatal(err)
		}
		steps, swap := 0, -1
		if g := tc.checks.graph; g != nil {
			steps = g.CrosscheckSteps
		}
		if l := tc.checks.lanes; l != nil {
			swap = l.RejectedSwap
		}
		src.Line("func @modelSSA(cfg @st.ModelConfig)(@st.Machine[@st.ModelState],error){cfg.SharedMemory=%t;return @st.CompileFixture(cfg,%s,%d,%d)}", shared, fn.Name(), steps, swap)
		addFixtureSource(t, dir, files, prefix+"layout", src.Bind(prefix))
		ids[i], _ = d.bind(prefix, fn, tc.checks)
		roots = append(roots, fn)
	}
	addManagedReference(t, dir, files, roots...)
	bin := d.build(t, dir, pkg.Pkg.Name(), files)
	for i, tc := range fixtures {
		t.Run(tc.name, func(t *testing.T) { runChecks(t, dir, bin, tc.name, ids[i]) })
	}
}

// Keep the standalone driver and compiler at the same revision even
// when a long test run overlaps another edit.
//
//go:embed internal/typed/testdata/standalone_test.go
var standaloneDriver []byte

// Compile and run outside the schedtest module. The isolated program
// receives only its generated Go declarations and the test driver.
func TestTypedStandalone(t *testing.T) {
	pkg := loadTestPackage(t, structDir)
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "go.mod"), []byte("module standalone\n\ngo 1.26\n"))
	loops := loadTestPackage(t, loopDir)
	fixed := loadTestPackage(t, "internal/compilertest/fixed")
	mutex := loadTestPackage(t, mutexDir)
	rw := loadTestPackage(t, rwDir)
	groups := loadTestPackage(t, waitGroupDir)
	channels := loadTestPackage(t, "internal/compilertest/selectcase")
	arrays := loadTestPackage(t, sliceDir)
	maps := loadTestPackage(t, "internal/compilertest/maps")
	race := loadTestPackage(t, "examples/race")
	for _, fn := range []*ssa.Function{
		loadTestPackage(t, "internal/compilertest/indexmem").Func("HeaderBounds"), maps.Func("MissingRead"), maps.Func("MissingWrite"),
		loadTestPackage(t, "examples/indexed").Func("Latency"), loadTestPackage(t, laneDir).Func("Collect"), loadTestPackage(t, atomicDir).Func("Panic"),
		groups.Func("Blocked"), groups.Func("Duplicate"), rw.Func("WrongRead"), rw.Func("WrongWrite"),
		pkg.Func("DeferPanic"), pkg.Func("DeferredBounds"), pkg.Func("TreeBudget"), pkg.Func("ViewBounds"), pkg.Func("RecoveryLoop"), pkg.Func("TextPanic"), pkg.Func("GuardedTree"), pkg.Func("Increasing"), pkg.Func("FramePairFault"),
		fixed.Func("NamedAssertion"), fixed.Func("HelperValues"), fixed.Func("Assert"), fixed.Func("HelperArg"), loops.Func("helperBudget"), loops.Func("spin"), loops.Func("limitEdge"), loops.Func("division"),
		channels.Func("ExpectActor"), channels.Func("ExpectHelper"), channels.Func("ExpectAfterRecovery"), channels.Func("UnexpectedAfterRecovery"), channels.Func("ReplaceRecovery"),
		channels.Func("NilPanic"), channels.Func("ErrorNilPanic"), channels.Func("CloseFirst"), channels.Func("Twice"), channels.Func("DeferredTwice"), channels.Func("DeferredNil"), channels.Func("DeferredPanic"), arrays.Func("IndexCases"), race.Func("PageHits"), race.Func("Restore"), mutex.Func("Double"), mutex.Func("Cycle"),
	} {
		name := fn.Name()
		depth := 1
		if fn == pkg.Func("DeferPanic") || fn == pkg.Func("DeferredBounds") {
			depth = 3
		}
		if fn == pkg.Func("TreeBudget") {
			depth = 32
		}
		code, err := (typed.Config{Depth: depth}).Compile(fn, name)
		if err != nil {
			t.Fatal(err)
		}
		writeTestFile(t, filepath.Join(dir, name+".go"), append([]byte("package standalone\n"), code...))
	}
	fn := fixtureSetup(t, loadTestPackage(t, modelDir).Func("TestYield"), "")
	const delay = "modeltest.retryDelay"
	for name, model := range map[string]ModelConfig{"RunDelay": {}, "YieldDelay": {Yield: []string{delay}}, "RejectDelay": {Reject: []string{delay}}} {
		a, err := analyze(fn, model)
		if err != nil {
			t.Fatal(err)
		}
		cfg, err := typedConfig(fn, &a)
		if err != nil {
			t.Fatal(err)
		}
		code, err := cfg.Compile(fn, name)
		if err != nil {
			t.Fatal(err)
		}
		writeTestFile(t, filepath.Join(dir, name+".go"), append([]byte("package standalone\n"), code...))
	}
	writeTestFile(t, filepath.Join(dir, "standalone_test.go"), standaloneDriver)
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "")
	t.Setenv("GOPROXY", "off")
	checkOverlaySuite(t, dir, "TestRecoveryLoop", "TestDelay", "TestAssertions", "TestSparseSnapshot", "TestWorkerSize", "TestTreeBudget", "TestTextPanic", "TestClosedChannels", "TestBounds", "TestLeafBudget", "TestStackLimit", "TestSnapshot", "TestFaults", "TestSpin", "TestInstructionLimit", "TestSharedCounters", "TestMutexExits", "TestArithmeticFault")
}

func TestTypedRejections(t *testing.T) {
	rejectTyped(t, "internal/compilertest/maps", "Rebound", "Unsupported", "NilWrite", "CheckWrite", "Growing", "TooLarge", "UnknownSize", "MapEscape", "ChangedOperand", "PausedOperand")
	rejectTyped(t, variantsDir, "panicReceiver")
	rejectTyped(t, "internal/compilertest/selectcase", "TypedNilPanic", "DeferredLoop", "DeferredRebind", "DeferredPointer")
	rejectTyped(t, loopDir, "checkRecurse", "checkWrite")
	rejectTyped(t, caseDir, "oncePanic", "onceFault", "onceNil", "onceNested", "onceDefer")
	rejectTyped(t, "internal/compilertest/fixed", "Unsupported", "SharedArgs", "LateStore", "AliasArgs", "PointerArg", "DynamicWidth", "NamedError")
	rejectTyped(t, rwDir, "EscapeLocker", "MutableLocker", "ReboundLocker")
	rejectTyped(t, mutexDir, "RebindCond", "ChangeLocker", "ReplaceSignal")
	rejectTyped(t, "internal/compilertest/progress", "Duplicate", "WriteTrigger", "WriteResponse", "WriteArray")
	rejectTyped(t, structDir, "replaceActor", "writeActor", "leakActor", "RepeatedCell")
	rejectTyped(t, structDir, "NilInterface", "PointerInterface", "ReadInterface", "PartialSwitch", "PointerSwitch", "LoopReceiver", "ReadForward", "PointerForward")
	rejectTyped(t, structDir, "RepeatedClosure", "NilCallback", "ReplaceCallback", "EscapeCallback", "RepeatedOutput", "RecordPointer", "ConditionalDefer", "Fields")
	rejectTyped(t, setupCallbackDir, "Mutable", "ActorStore", "Escaped", "Dynamic", "Nil", "Foreign")
	rejectTyped(t, setupHelperDir, "Recursive", "Nil", "CapturedStore", "NilResult")
	rejectTyped(t, waitGroupDir, "Underflow", "Overflow", "DeferredWait", "Indirect", "LoopDefer")
	rejectTyped(t, atomicDir, "LoopDefer", "Pointer", "Box", "Address", "WriteCheck", "Unknown")
}

// These negative fixtures exercise assumptions that the older emitter
// does not check. Require a diagnostic here and in the linked survey.
var typedRejections = map[string][]string{
	"internal/compilertest/indexmem": {"ShortInitial", "ShortPublication", "ShortDynamicView", "ReplaceBeforeAppend", "DetachedAppend"},
	loopDir:                          {"checkPastEnd", "checkAfterLoop", "checkDifferentCells"},
	sliceDir:                         {"WrongRoot"},
	structDir:                        {"SharedSlots"},
}

func TestTypedSafety(t *testing.T) {
	for dir, names := range typedRejections {
		t.Run(dir, func(t *testing.T) { rejectTyped(t, dir, names...) })
	}
}

func rejectTyped(t *testing.T, dir string, names ...string) {
	t.Helper()
	pkg := loadTestPackage(t, dir)
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			fn := pkg.Func(name)
			src, err := (typed.Config{Depth: 8}).Compile(fn, "State")
			d, ok := errors.AsType[*scanner.Error](err)
			if len(src) != 0 || !ok || !d.Pos.IsValid() || d.Pos.Filename == "" {
				t.Fatalf("want source rejection for %s, got %v", fn, err)
			}
		})
	}
}

// Standalone snapshots may use standard Go formatting for assertions.
func checkStandalone(t *testing.T, fn *ssa.Function, code []byte) {
	t.Helper()
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "generated.go", "package standalone\n"+string(code), 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := (&types.Config{Importer: importer.Default()}).Check("standalone", fset, []*ast.File{file}, nil); err != nil {
		t.Fatalf("%s: %v\n%s", fn, err, code)
	}
}

func typedSettings(fn *ssa.Function, shared bool) (typed.Config, error) {
	a, err := analyze(fn, ModelConfig{SharedMemory: shared})
	if err != nil {
		return typed.Config{}, err
	}
	return typedConfig(fn, &a)
}

func typedBenchmark(fn *ssa.Function) ([]byte, error) {
	cfg, err := typedSettings(fn, false)
	if err != nil {
		return nil, err
	}
	src, err := cfg.Machine(fn)
	if err != nil {
		return nil, err
	}
	return format.Source(src.Bind(""))
}

// Exercise the real child lookup and both public search entry points.
// Only typed factories are registered for the named setups.
func TestTypedWorkflow(t *testing.T) {
	t.Run("allocation", func(t *testing.T) {
		checkTypedPackage(t, modelDir, "model_test.go", nil, []string{"TestPartialAllocationOrder"})
	})
	t.Run("closure", func(t *testing.T) {
		checkTypedPackage(t, modelDir, "closure_test.go", nil, []string{"TestClosureRelocation"})
	})
	t.Run("lanemutex", func(t *testing.T) { checkTypedPackage(t, modelDir, "lanes_test.go", nil, []string{"TestLaneMutexKey"}) })
	t.Run("mutations", func(t *testing.T) {
		checkTypedPackage(t, modelDir, "mutation_test.go", []string{"notification", "publish", "reuse", "increment", "readCursor"}, []string{"TestMutations"})
	})
	t.Run("constants", func(t *testing.T) {
		checkTypedPackage(t, modelDir, "conversion_test.go", nil, []string{"TestConstantText", "TestIntegralConstants"})
	})
	t.Run("recover", func(t *testing.T) {
		checkTypedPackage(t, modelDir, "progress_test.go", nil, []string{"TestReplayAfterRecover"})
		checkTypedPackage(t, modelDir, "recover_test.go", nil, []string{"TestRecover", "TestRecoverNested", "TestRecoverAfterPark", "TestRecoverValue", "TestRecoverRepanic", "TestUnrecoveredRuntimeError"})
		checkTypedPackage(t, modelDir, "native_safety_test.go", nil, []string{"TestLegacyPanicNil"})
	})
	t.Run("maprange", func(t *testing.T) { checkTypedPackage(t, modelDir, "map_test.go", nil, []string{"TestRangeBlankKey"}) })
	t.Run("dependencies", func(t *testing.T) {
		checkTypedPackage(t, modelDir, "dependencies_test.go", nil, []string{"TestDependencies"})
	})
	t.Run("buffers", func(t *testing.T) {
		checkTypedPackage(t, modelDir, "diagnose_test.go", nil, []string{"TestChannelWaitHistory"})
		checkTypedPackage(t, "internal/compilertest/caseinput", "channel.go", []string{"Prefilled", "ChannelAlias", "Pipe", "Signals", "Drain"}, []string{"TestPrefillSize", "TestChannelAlias", "TestChannelSize", "TestPipeShared"})
	})
	t.Run("local", func(t *testing.T) {
		checkTypedPackage(t, caseDir, "local_test.go", []string{"testLocal"}, []string{"TestLocal"})
	})
	t.Run("zero", func(t *testing.T) {
		checkTypedPackage(t, modelDir, "case_sync_test.go", nil, []string{"TestCaseSyncFields", "TestCaseSyncFieldsInUse"})
		checkTypedPackage(t, "internal/compilertest/caseinput", "sync_test.go", []string{"syncSetup", "emptySync", "setOnce", "syncWorkers"}, []string{"TestSyncInput"})
	})
	t.Run("names", func(t *testing.T) {
		checkTypedPackage(t, "internal/compilertest/boundary", "setup_test.go", []string{"namedActors"}, []string{"TestCaseActorNames"})
		checkTypedPackage(t, modelDir, "sync_test.go", nil, []string{"TestParkedReader"})
	})
	t.Run("wait", func(t *testing.T) {
		checkTypedPackage(t, modelDir, "sync_test.go", nil, []string{"TestConditionWaitGraph", "TestSignalInSetup"})
	})
	t.Run("entry", func(t *testing.T) {
		checkTypedPackage(t, modelDir, "entry_test.go", nil, []string{"TestEntry", "TestEntryConflict", "TestEntryClock"})
	})
	t.Run("stringViews", func(t *testing.T) {
		checkTypedPackage(t, "internal/compilertest/boundary", "text_test.go", nil, []string{"TestStringSnapshot"})
		checkTypedPackage(t, effectsDir, "string_access_test.go",
			[]string{"sliceStringRead", "runeStringRead"}, []string{"TestCompiledStringAccess"})
	})
	t.Run("replacement", func(t *testing.T) {
		checkTypedPackage(t, "internal/compilertest/boundary", "memory_test.go", nil, []string{"TestSharedReplacement"})
	})
	t.Run("setupBindings", func(t *testing.T) {
		checkTypedPackage(t, setupCaseDir, "program_test.go", []string{"Bindings", "Branches", "Views", "DistinctViews", "DistinctRecords", "Rotate", "Width", "Nested", "Channels"}, []string{"TestSetupShared"})
	})
	t.Run("readerOwners", func(t *testing.T) {
		checkTypedPackage(t, readerOwnerDir, "program_test.go", []string{"Grouped", "Stranded", "Nested", "Gap", "Store"}, []string{"TestCaseReaderOwner", "TestShared"})
	})
	t.Run("runtimeFaults", func(t *testing.T) {
		checkTypedPackage(t, effectsDir, "runtime_faults_test.go",
			[]string{"runtimeShift", "runtimeShiftHelper", "runtimePointerRead", "runtimePointerEntry", "runtimeResliceThree", "runtimeMakeNegative", "runtimeReslice", "runtimeMakeSlice", "runtimePointer"}, []string{"TestCompiledRecoverRuntimeFaults"})
	})
	t.Run("sliceFaults", func(t *testing.T) {
		checkTypedPackage(t, effectsDir, "fault_replay_test.go",
			[]string{"runtimeDivide", "invalidLow", "invalidMax", "invalidHigh", "invalidMake"}, []string{"TestCompiledRuntimeFaultReplay"})
	})
	t.Run("records", func(t *testing.T) {
		checkTypedPackage(t, "internal/compilertest/progress", "script_test.go",
			[]string{"recordChanges", "TestRecordInputChanges"}, []string{"TestRecordChanges", "TestRecordInputChanges"})
	})
	t.Run("reports", func(t *testing.T) {
		checkTypedPackage(t, modelDir, "diagnose_test.go", nil, []string{"TestLoopFieldChanges", "TestOneWordChanges", "TestFastLoopLimit"})
	})
	t.Run("receiver", func(t *testing.T) {
		checkTypedPackage(t, modelDir, "loading_test.go", nil, []string{"TestAliasMethod", "TestCopyAlias"})
		checkTypedPackage(t, variantsDir, "setup_test.go", []string{"copyReceiver"}, []string{"TestCopyReceiver"})
	})
	t.Run("clock", func(t *testing.T) {
		checkTypedWorkflow(t, clockDir, []string{"Sleepers", "DelayedWrite", "Elapsed", "Extremes", "OutOfRange", "ReusedChannel"}, []string{"TestClock", "TestClockHistory", "TestArithmetic", "TestOneShot"})
	})
	t.Run("ledger", func(t *testing.T) {
		checkTypedWorkflow(t, "examples/ledger", []string{"Payments", "Declined"}, []string{"TestLedger", "TestDeclined"})
	})
	t.Run("aliases", func(t *testing.T) {
		checkTypedWorkflow(t, "internal/compilertest/boundary", []string{"sharedAlias", "sharedDynamic", "sharedLock"}, []string{"TestSharedAliases", "TestSharedLockHistory"})
	})
	t.Run("matrix", func(t *testing.T) {
		checkTypedPackage(t, "internal/compilertest/boundary", "array_test.go", nil, []string{"TestCaseNestedArray"})
	})
	t.Run("text", func(t *testing.T) {
		checkTypedPackage(t, "internal/compilertest/boundary", "text_test.go", []string{"inSetup", "inActor", "inCheck"}, []string{"TestCaseTextLimit"})
	})
	t.Run("calculated", func(t *testing.T) {
		checkTypedPackage(t, "internal/compilertest/boundary", "setup_test.go", []string{"calculated", "configure", "workers"}, []string{"TestCaseSetupValues", "TestCaseSetupBranches", "TestCaseSetupSize"})
	})
	t.Run("inputs", func(t *testing.T) {
		checkTypedPackage(t, "internal/compilertest/boundary", "atomic_test.go", nil, []string{"TestCaseAtomic", "TestCaseSetupMethod", "TestCaseSetupLoop", "TestCaseSetupHelper", "TestCaseSetupGroupAfterActor"})
	})
	t.Run("trylocks", func(t *testing.T) {
		checkTypedPackage(t, "internal/compilertest/boundary", "trylock_test.go", nil, []string{"TestCaseTryLock", "TestCaseTryLockAnalysis", "TestCaseTryLockAccess"})
	})
	t.Run("panicnil", func(t *testing.T) {
		checkTypedPackage(t, "internal/compilertest/boundary", "panicnil_test.go", []string{"nilArgument", "variable"}, []string{"TestPanicNilSetting"})
	})
	t.Run("barrier", func(t *testing.T) {
		checkTypedWorkflow(t, "examples/barrier", []string{"Batch"}, []string{"TestBatch"})
	})
	t.Run("mailbox", func(t *testing.T) {
		checkTypedWorkflow(t, "examples/mailbox", []string{"Contended", "Timed"}, []string{"TestWaiterSymmetry", "TestReversibleWaits"})
	})
	t.Run("assertions", func(t *testing.T) {
		checkTypedWorkflow(t, "internal/compilertest/fixed", []string{"Assert", "HelperValues", "NamedAssertion", "FormatPause"}, []string{"TestAssertionReplay"})
	})
	t.Run("transfer", func(t *testing.T) {
		checkTypedWorkflow(t, "examples/rowbuffer", []string{"transferFixed", "Transfer", "Interruptible"}, []string{"TestInterruptible", "TestDeadlineRace", "TestTransfer", "TestTransferCheckpoint", "TestTransferSymmetry"})
	})
	t.Run("indexed", func(t *testing.T) {
		checkTypedWorkflow(t, "examples/indexed", []string{"Latency"}, []string{"TestLatency"})
	})
	t.Run("readonly", func(t *testing.T) {
		checkTypedPackage(t, choicesDir, "readonly_test.go", []string{"conditionalWrite", "invalidConditions", "WriteTrigger", "WriteResponse", "writeEventually", "writeCover"}, []string{"TestReadOnly"})
		checkTypedPackage(t, modelDir, "progress_test.go", nil, []string{"TestEventuallyReadOnly", "TestEventuallyRejectsNotification"})
	})
	t.Run("progress", func(t *testing.T) {
		checkTypedWorkflow(t, "internal/compilertest/progress", []string{"Change", "Responses"}, []string{"TestProgress"})
	})
	t.Run("options", func(t *testing.T) {
		checkTypedPackage(t, choicesDir, "options_test.go", []string{
			"dynamicOptions", "mutableNames", "partialNames", "computedNames", "helperOptions",
			"snapshotOptions", "arrayOptions", "copyOptions", "sharedOptions",
		}, []string{"TestDynamicChoices"})
	})
	t.Run("case", func(t *testing.T) {
		checkTypedWorkflow(t, caseDir, []string{"Pick", "FromValue", "FromScalar", "FromPointer", "Conditional"}, []string{"TestCaseIsolation", "TestConditionalGroup"})
	})
	t.Run("lanes", func(t *testing.T) {
		checkTypedWorkflow(t, "internal/compilertest/laneobserver", []string{"Callback"}, []string{"TestCaseObserver"})
	})
	t.Run("choices", func(t *testing.T) {
		checkTypedWorkflow(t, choicesDir, []string{"computed"}, []string{"TestComputedChoices"})
	})
	t.Run("race", func(t *testing.T) {
		checkTypedWorkflow(t, "examples/race", []string{"PageHits", "Restore"}, []string{"TestSymmetry", "TestWrongSymmetry", "TestCheck", "TestCompact", "TestConfiguredReplay", "TestLostHit", "TestRestoreConflicts"})
	})
	t.Run("selectcase", func(t *testing.T) {
		checkTypedWorkflow(t, "examples/selectcase", []string{"JobResult", "Stream", "QueuedResult"}, []string{"TestJobResult", "TestJobResultAgainstGo", "TestQueuedResult", "TestStream"})
	})
}
func checkTypedWorkflow(t *testing.T, dir string, roots, tests []string) {
	t.Helper()
	checkTypedPackage(t, dir, "", roots, tests)
}

func checkTypedPackage(t *testing.T, dir, source string, roots, tests []string) {
	t.Helper()
	meta, err := gosource.List(dir)
	if err != nil {
		t.Fatal(err)
	}
	if source == "" {
		source = append(meta.GoFiles, meta.TestGoFiles...)[0]
	}
	paths, err := meta.TestFiles(source)
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := loadPackage(meta, paths)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	tmp := t.TempDir()
	link, err := newTestLinker(meta, tmp, files)
	if err != nil {
		t.Fatal(err)
	}
	c := link.compiler(pkg)

	// A root can declare a setup directly or own several literals.
	if len(roots) == 0 {
		roots = tests
	}
	all := setupRoots(pkg)
	var setups []*ssa.Function
	for _, name := range roots {
		root := pkg.Func(name)
		n := len(setups)
		for _, fn := range all {
			owner := fn
			for owner.Parent() != nil {
				owner = owner.Parent()
			}
			if owner == root {
				setups = append(setups, fn)
			}
		}
		if len(setups) == n {
			t.Fatalf("missing scenario in %s.%s", dir, name)
		}
	}
	for _, fn := range setups {
		for _, shared := range []bool{false, true} {
			r := setupRequest{host: fn, shared: shared, specialize: emitTypedTemplate}
			layout, err := r.layout(link.blocks)
			if err != nil {
				t.Fatal(err)
			}
			if layout.fixed == nil {
				t.Fatalf("%s (shared=%t) has no typed snapshot: %v", fn, shared, layout.rejection)
			}
			addr := setupPosition(pkg.Pkg.Path(), fn)
			if err := c.register(addr, selection{literal: fn.Parent() != nil, shared: shared}, layout, ""); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
	if err := c.finishBlocks(); err != nil {
		t.Fatal(err)
	}
	bin, err := buildOverlayTest(t, gosource.Build{Context: t.Context()}, dir, tmp, files)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range tests {
		t.Run(name, func(t *testing.T) { requireTest(t, dir, bin, name) })
	}
}

func TestTypedMapOperand(t *testing.T) {
	const dir = "internal/compilertest/dynamic"
	checkTyped(t, dir, false, []typedFixture{{"exercise", graph(7, 7, 2, 2)}})
	checkTyped(t, dir, true, []typedFixture{{"exercise", graph(55, 55, 2, 2)}})
}

func TestTypedMaps(t *testing.T) {
	const dir = "internal/compilertest/maps"
	full := graph(1, 1, 1, 1)
	full.graph.CrosscheckSteps = 4096
	checkTyped(t, dir, false, []typedFixture{
		{"Erase", graph(3, 5, 3, 3)}, {"Alias", graph(6, 7, 2, 2)}, {"Merge", graph(8, 12, 6, 6)},
		{"Range", graph(5, 5, 3, 3)}, {"Group", graph(26, 54, 29, 90)},
		{"Repeated", graph(1, 1, 1, 1)}, {"LocalRange", graph(8, 12, 5, 6)}, {"LocalDead", graph(3, 4, 2, 2)},
		{"Nested", graph(8, 12, 5, 6)}, {"FullTable", full},
		{"Forward", graph(3, 3, 1, 1)}, {"Totals", graph(7, 7, 1, 1)},
		{"Borrow", graph(5, 5, 2, 2)}, {"Missing", graph(1, 1, 1, 1)},
	})
	checkTyped(t, dir, true, []typedFixture{
		{"Alias", graph(21, 22, 2, 2)}, {"Merge", graph(30, 57, 29, 90)}, {"Range", graph(13, 13, 3, 3)},
	})
}

// A contract inserts local Go stubs. Their bodies are inert outside
// the model, so emitting them as helpers would erase the precondition.
func TestTypedContractStub(t *testing.T) {
	pkg := loadTestPackage(t, variantsDir)
	fn := pkg.Func("checkedLiteral").AnonFuncs[0]
	for _, shared := range []bool{false, true} {
		r := setupRequest{host: fn, shared: shared, specialize: emitTypedTemplate}
		got, err := r.layout(frameShapes{})
		if err != nil || got.fixed != nil || got.rejection == nil {
			t.Errorf("shared=%t: want managed contract, got fixed=%t, rejection %v, error %v", shared, got.fixed != nil, got.rejection, err)
		}
	}
}

func TestTypedSetupLocks(t *testing.T) {
	pkg := loadTestPackage(t, modelDir)
	for _, tc := range []struct {
		fn                       *ssa.Function
		states, steps, runs, all int
	}{
		{pkg.Func("tryBehindWriter"), 143, 310, 168, 17945},
		{fixtureSetup(t, pkg.Func("TestWriterMutexWindows"), "Unlock"), 17, 24, 8, 12},
		{fixtureSetup(t, pkg.Func("TestAnnouncedWriter"), ""), 21, 29, 9, 15},
	} {
		t.Run(tc.fn.Name(), func(t *testing.T) {
			code, err := typedBenchmark(tc.fn)
			if err != nil {
				t.Fatal(err)
			}
			checkCompiledGraph(t, modelDir, tc.fn, appendModelFactory(tc.fn, code), tc.states, tc.steps, tc.runs, tc.all, 0)
		})
	}
}

func TestTypedDeferredReceives(t *testing.T) {
	faults := func(paths, panics int) machineChecks {
		return machineChecks{graph: &fixtureargs.Graph{Paths: paths, Panics: panics}}
	}
	checkTyped(t, structDir, false, []typedFixture{
		{"DeferredReceive", graph(15, 23, 9, 18)},
		{"DeferredReceivePanic", faults(18, 18)},
		{"DeferredDivide", faults(36, 18)},
	})
	checkTyped(t, structDir, true, []typedFixture{
		{"DeferredReceive", graph(73, 116, 44, 648)},
		{"DeferredReceivePanic", faults(448, 448)},
		{"DeferredDivide", faults(1096, 448)},
	})
}

func TestTypedDeferredResults(t *testing.T) {
	checkTyped(t, structDir, false, []typedFixture{
		{"RecoverBool", graph(26, 35, 10, 16)},
		{"RecoveredResult", machineChecks{graph: graphCheck(10, 12, 4, 4, 1)}},
		{"DeferredPair", graph(61, 61, 16, 16)},
		{"DeferredElement", graph(60, 100, 42, 252)},
		{"RecoveryWrites", graph(14, 17, 4, 4)},
		{"NestedRecovery", machineChecks{graph: graphCheck(11, 15, 5, 8, 5)}},
	})
	checkTyped(t, structDir, true, []typedFixture{
		{"DeferredPair", graph(483, 483, 16, 16)},
		{"DeferredElement", graph(2055, 3984, 1931, 0)},
		{"RecoveryWrites", graph(79, 82, 4, 4)},
		{"NestedRecovery", machineChecks{graph: graphCheck(46, 50, 5, 8, 22)}},
		{"RecoverBool", machineChecks{graph: graphCheck(116, 125, 10, 16, 6)}},
		{"RecoveredResult", machineChecks{graph: graphCheck(35, 37, 4, 4, 1)}},
	})
}

func TestTypedPanicPayloads(t *testing.T) {
	checkTyped(t, "internal/compilertest/selectcase", false, []typedFixture{{"ExpectOuter", graph(5, 6, 2, 2)}, {"UnexpectedHelper", graph(5, 6, 2, 2)}})
	checkTyped(t, structDir, false, []typedFixture{
		{"PayloadTypes", graph(8, 13, 6, 6)},
		{"PayloadRuntime", graph(7, 11, 5, 5)},
		{"PayloadReplacement", graph(4, 6, 3, 3)},
		{"PayloadPaused", graph(4, 4, 1, 1)},
	})
	checkTyped(t, "internal/compilertest/selectcase", true, []typedFixture{{"ExpectOuter", graph(22, 23, 2, 2)}, {"UnexpectedHelper", graph(22, 23, 2, 2)}})
	checkTyped(t, structDir, true, []typedFixture{
		{"PayloadTypes", graph(108, 113, 6, 6)},
		{"PayloadRuntime", graph(52, 56, 5, 5)},
		{"PayloadReplacement", machineChecks{graph: graphCheck(8, 10, 3, 3, 2)}},
		{"PayloadPaused", graph(10, 10, 1, 1)},
	})
}

func TestTypedRecoveredValues(t *testing.T) {
	for _, shared := range []bool{false, true} {
		checkTyped(t, "internal/compilertest/selectcase", shared, []typedFixture{
			{"ExpectAfterRecovery", machineChecks{graph: &fixtureargs.Graph{Paths: 2, Panics: 1}}},
		})
	}
	pkg := loadTestPackage(t, modelDir)
	for _, row := range []string{"recover panic of a nil error", "recover panic of a zero value"} {
		t.Run(row, func(t *testing.T) {
			fn := fixtureSetup(t, pkg.Func("TestGoBehavior"), row)
			code, err := typedBenchmark(fn)
			if err != nil {
				t.Fatal(err)
			}
			checkCompiledGraph(t, modelDir, fn, appendModelFactory(fn, code), 1, 1, 1, 1, 0)
		})
	}
}

func TestTypedLaneOperands(t *testing.T) {
	pkg := loadTestPackage(t, modelDir)
	owner := pkg.Func("TestOperandOrderLanes")
	for _, row := range []string{"first", "changed"} {
		fn := fixtureSetup(t, owner, row)
		cfg, err := typedSettings(fn, false)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := cfg.Machine(fn); err == nil {
			t.Fatalf("accepted unsafe lane operand in %s", row)
		}
	}
}

func runTypedProbes(t *testing.T, probes []modelProbe) {
	t.Helper()
	runProbeGroup(t, modelDir, probes, func(fn, _ *ssa.Function) (compiler.Source, error) {
		cfg, err := typedSettings(fn, false)
		if err != nil {
			return nil, err
		}
		return cfg.Machine(fn)
	})
}

func TestTypedLaneGraphs(t *testing.T) {
	runTypedProbes(t, []modelProbe{
		{"OperandOrder", "TestOperandOrderLanes", "own", partitions(143, 352, 81, 184)},
		{"IndependentEntry", "TestIndependentEntry", "", partitions(26, 54, 9, 12)},
		{"Inferred", "inferIndependentLanes", "", partitions(8, 12, 5, 6)},
		{"PeerPointer", "TestLaneOther", "pointer", partitions(8, 12, 6, 8)},
		{"PeerIndex", "TestLaneOther", "index", partitions(8, 12, 6, 8)},
	})
}

func TestTypedChannelHistory(t *testing.T) {
	runTypedProbes(t, []modelProbe{{"History", "TestChannelWaitHistory", "", fixedProbe("ChannelHistory")}})
}

func TestTypedLaneReaders(t *testing.T) {
	var tests []modelProbe
	for _, row := range []string{"slot", "slot by plain number", "slot after a check", "other slot", "other slot by remainder", "slot by slice", "slot by pointer", "slot by struct"} {
		tests = append(tests, modelProbe{row, "TestLanesIndexUses", row, partitions(18, 28, 10, 14)})
	}
	for _, row := range []string{"constant", "remainder", "last"} {
		tests = append(tests, modelProbe{row, "TestLanesIndexUses", row, machineChecks{replay: &fixtureargs.Replay{Schedules: []string{"1,1,1"}}}})
	}
	runTypedProbes(t, tests)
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
	runTypedProbes(t, tests)
}
