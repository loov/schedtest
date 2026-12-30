package schedtest

import (
	"bytes"
	_ "embed"
	"fmt"
	"testing"

	"github.com/loov/schedtest/internal/compiler"
	"github.com/loov/schedtest/internal/gosource"
	"golang.org/x/tools/go/ssa"
)

//go:embed examples/indexed/_checks/indexed.go
var probeIndexed []byte

//go:embed examples/race/_checks/restore.go
var probeRestore []byte

//go:embed examples/selectcase/_checks/channels.go
var probeChannels []byte

func TestSnapshotIndexed(t *testing.T) {
	const dir = "examples/indexed"
	fn := loadTestPackage(t, dir).Func("Latency")
	code, err := compileSnapshot(fn)
	if err != nil {
		t.Fatal(err)
	}
	checkSnapshotFixture(t, dir, probeIndexed, code)
}

func TestSnapshotRestore(t *testing.T) {
	const dir = "examples/race"
	fn := loadTestPackage(t, dir).Func("Restore")
	src, err := compileSnapshot(fn)
	if err != nil {
		t.Fatal(err)
	}
	checkSnapshotFixture(t, dir, probeRestore, src)
}

func TestSnapshotDelivery(t *testing.T) {
	const dir = "examples/channel"
	fn := fixtureSetup(t, loadTestPackage(t, dir).Func("TestDelivery"), "")
	checkSnapshotGraph(t, dir, fn, 9, 12, 4, 6)
}

func TestSnapshotCounter(t *testing.T) {
	const dir = "examples/basic"
	checkSnapshotGraph(t, dir, fixtureSetup(t, loadTestPackage(t, dir).Func("TestCounter"), ""), 8, 12, 5, 6)
}

func TestSnapshotInlineCheck(t *testing.T) {
	const dir = "examples/race"
	checkSnapshotGraph(t, dir, fixtureSetup(t, loadTestPackage(t, dir).Func("TestInlineCheck"), ""), 6, 8, 3, 4)
}

// Build all three factories together so the probes can inspect their
// terminal values and replay individual handoffs.
func TestCompiledChannelSchedules(t *testing.T) {
	const dir = "examples/selectcase"
	pkg := loadTestPackage(t, dir)
	files := map[string]string{}
	for _, name := range []string{"JobResult", "QueuedResult", "Stream"} {
		src, err := snapshotSource(pkg.Func(name), false)
		if err != nil {
			t.Fatal(err)
		}
		addFixtureSource(t, dir, files, name, src.Bind(name+"_"))
	}
	bin := buildMachineTest(t, dir, probeChannels, files)
	requireTest(t, dir, bin, "TestChannelSchedules")
}

func TestCompiledBarrier(t *testing.T) {
	const dir = "examples/barrier"
	checkSnapshotGraph(t, dir, loadTestPackage(t, dir).Func("Batch"), 52, 108, 57, 630)
}

func TestCompiledSignal(t *testing.T) {
	const dir = "examples/signal"
	checkSnapshotGraph(t, dir, loadTestPackage(t, dir).Func("Ready"), 12, 17, 6, 7)
}

func TestCompiledLedger(t *testing.T) {
	const dir = "examples/ledger"
	runProbes(t, dir, false, []modelProbe{
		modelGraph("Payments", 40, 68, 31, 80),
		modelGraph("Declined", 3, 3, 2, 2),
	})
}

func TestCompiledMailbox(t *testing.T) {
	const dir = "examples/mailbox"
	runProbes(t, dir, false, []modelProbe{
		modelGraph("Ready", 9, 13, 5, 6),
		modelGraph("Contended", 115, 304, 190, 7092),
		modelGraph("Timed", 142, 308, 168, 3972),
	})
}

func TestCompiledRowBuffer(t *testing.T) {
	const dir = "examples/rowbuffer"
	runProbes(t, dir, false, []modelProbe{
		modelGraph("Transfer", 1387, 4332, 2946, 0),
		modelGraph("Interruptible", 49584, 180748, 131209, 0),
	})
}

//go:embed examples/race/_checks/page_hits.go
var probeHits []byte

func TestLostHitSchedule(t *testing.T) {
	const dir = "examples/race"
	src, err := compileSnapshot(loadTestPackage(t, dir).Func("PageHits"))
	if err != nil {
		t.Fatal(err)
	}
	checkSnapshotFixture(t, dir, probeHits, src)
}

func TestTypedRace(t *testing.T) {
	checkTyped(t, "examples/race", false, []typedFixture{{"PageHits", graph(1120, 2804, 1688, 0)}})
}

func TestTypedLedger(t *testing.T) {
	checkTyped(t, "examples/ledger", false, []typedFixture{{"Payments", graph(40, 68, 31, 80)}, {"Declined", graph(3, 3, 2, 2)}})
	checkTyped(t, "examples/ledger", true, []typedFixture{{"Declined", graph(19, 19, 2, 2)}})
}

func TestTypedTransfer(t *testing.T) {
	checkTyped(t, "examples/rowbuffer", false, []typedFixture{{"transferFixed", graph(1387, 4332, 2946, 0)}, {"Transfer", graph(1387, 4332, 2946, 0)}})
}

func TestTypedHistogram(t *testing.T) {
	checkTyped(t, "examples/indexed", false, []typedFixture{{"Latency", graph(1014, 2994, 1990, 0)}})
}

const snapshotDir = "internal/compiler/testdata/snapshots"

//go:embed internal/compiler/testdata/snapshots/_checks/snapshots.go
var snapshotChecks []byte

// Build factories from several packages in one binary to exercise their
// private fields and methods directly. Only the package clause changes.
func addIsolatedSnapshot(t *testing.T, files map[string]string, name string, src compiler.Source) {
	t.Helper()
	_, body, ok := bytes.Cut(src.Bind(name+"_"), []byte("\n"))
	if !ok {
		t.Fatal("missing snapshot package clause")
	}
	code := append([]byte("package snapshots\n"), body...)
	code = fmt.Appendf(code, "\ntype %s = %s_worldSSA\n", name, name)
	addFixtureSource(t, snapshotDir, files, name, code)
}

func TestSnapshotExecution(t *testing.T) {
	pkg := loadTestPackage(t, structDir)
	files := map[string]string{}
	addFixtureSource(t, snapshotDir, files, "checks", snapshotChecks)
	add := func(fn *ssa.Function, name string, cfg compiler.Config) {
		src, err := cfg.Machine(fn)
		if err != nil {
			t.Fatalf("%s: %v", fn, err)
		}
		addIsolatedSnapshot(t, files, name, src)
	}
	loops := loadTestPackage(t, loopDir)
	scalars := loadTestPackage(t, "internal/compilertest/scalars")
	mutex := loadTestPackage(t, mutexDir)
	rw := loadTestPackage(t, rwDir)
	groups := loadTestPackage(t, waitGroupDir)
	channels := loadTestPackage(t, "internal/compilertest/selectcase")
	arrays := loadTestPackage(t, sliceDir)
	maps := loadTestPackage(t, "internal/compilertest/maps")
	race := loadTestPackage(t, "examples/race")
	for _, fn := range []*ssa.Function{
		loadTestPackage(t, choicesDir).Func("choiceWidths"), mutex.Func("Reset"),
		loadTestPackage(t, "internal/compilertest/indexmem").Func("HeaderBounds"), maps.Func("MissingRead"), maps.Func("MissingWrite"),
		loadTestPackage(t, "examples/indexed").Func("Latency"), loadTestPackage(t, laneDir).Func("Collect"), loadTestPackage(t, atomicDir).Func("Panic"),
		groups.Func("Blocked"), groups.Func("Duplicate"), rw.Func("WrongRead"), rw.Func("WrongWrite"),
		pkg.Func("DeferPanic"), pkg.Func("DeferredBounds"), pkg.Func("TreeBudget"), pkg.Func("ViewBounds"), pkg.Func("RecoveryLoop"), pkg.Func("TextPanic"), pkg.Func("GuardedTree"), pkg.Func("Increasing"), pkg.Func("FramePairFault"),
		scalars.Func("NamedAssertion"), scalars.Func("HelperValues"), scalars.Func("Assert"), scalars.Func("HelperArg"), loops.Func("helperBudget"), loops.Func("spin"), loops.Func("limitEdge"), loops.Func("division"),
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
		add(fn, name, compiler.Config{Depth: depth})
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
		add(fn, name, cfg)
	}
	bin, err := buildOverlayTest(t, gosource.Build{Context: t.Context()}, snapshotDir, t.TempDir(), files)
	if err != nil {
		t.Fatal(err)
	}
	runSuite(t, snapshotDir, bin, "TestWaitGroup", "TestPanicThroughStores", "TestChoiceWidths", "TestRecoveryLoop", "TestDelay", "TestAssertions", "TestSparseSnapshot", "TestWorkerSize", "TestTreeBudget", "TestTextPanic", "TestClosedChannels", "TestBounds", "TestLeafBudget", "TestStackLimit", "TestSnapshot", "TestFaults", "TestSpin", "TestInstructionLimit", "TestSharedCounters", "TestMutexExits", "TestArithmeticFault")
}
