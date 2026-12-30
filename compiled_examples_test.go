package schedtest

import (
	_ "embed"
	"testing"
)

//go:embed examples/indexed/_checks/indexed.go
var probeIndexed []byte

//go:embed examples/race/_checks/restore.go
var probeRestore []byte

//go:embed examples/selectcase/_checks/channels.go
var probeChannels []byte

func TestFixedIndexed(t *testing.T) {
	const dir = "examples/indexed"
	fn := loadTestPackage(t, dir).Func("Latency")
	code, err := compileSnapshot(fn)
	if err != nil {
		t.Fatal(err)
	}
	checkFixedFixture(t, dir, probeIndexed, code)
}

func TestFixedRestore(t *testing.T) {
	const dir = "examples/race"
	fn := loadTestPackage(t, dir).Func("Restore")
	src, err := compileSnapshot(fn)
	if err != nil {
		t.Fatal(err)
	}
	checkFixedFixture(t, dir, probeRestore, src)
}

func TestFixedDelivery(t *testing.T) {
	const dir = "examples/channel"
	fn := fixtureSetup(t, loadTestPackage(t, dir).Func("TestDelivery"), "")
	checkFixedGraph(t, dir, fn, 9, 12, 4, 6)
}

func TestFixedCounter(t *testing.T) {
	const dir = "examples/basic"
	checkFixedGraph(t, dir, fixtureSetup(t, loadTestPackage(t, dir).Func("TestCounter"), ""), 8, 12, 5, 6)
}

func TestFixedInlineCheck(t *testing.T) {
	const dir = "examples/race"
	checkFixedGraph(t, dir, fixtureSetup(t, loadTestPackage(t, dir).Func("TestInlineCheck"), ""), 6, 8, 3, 4)
}

// Build all three factories together so the probes can inspect their
// terminal values and replay individual handoffs.
func TestCompiledChannelSchedules(t *testing.T) {
	const dir = "examples/selectcase"
	pkg := loadTestPackage(t, dir)
	files := map[string]string{}
	for _, name := range []string{"JobResult", "QueuedResult", "Stream"} {
		src, err := typedSource(pkg.Func(name))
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
	checkFixedGraph(t, dir, loadTestPackage(t, dir).Func("Batch"), 52, 108, 57, 630)
}

func TestCompiledSignal(t *testing.T) {
	const dir = "examples/signal"
	checkFixedGraph(t, dir, loadTestPackage(t, dir).Func("Ready"), 12, 17, 6, 7)
}

func TestCompiledLedger(t *testing.T) {
	const dir = "examples/ledger"
	runProbes(t, dir, []modelProbe{
		modelGraph("Payments", 40, 68, 31, 80),
		modelGraph("Declined", 3, 3, 2, 2),
	})
}

func TestCompiledMailbox(t *testing.T) {
	const dir = "examples/mailbox"
	runProbes(t, dir, []modelProbe{
		modelGraph("Ready", 9, 13, 5, 6),
		modelGraph("Contended", 115, 304, 190, 7092),
		modelGraph("Timed", 142, 308, 168, 3972),
	})
}

func TestCompiledRowBuffer(t *testing.T) {
	const dir = "examples/rowbuffer"
	runProbes(t, dir, []modelProbe{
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
	checkFixedFixture(t, dir, probeHits, src)
}
