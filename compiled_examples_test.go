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
	code, err := compileFixedSetup(fn)
	if err != nil {
		t.Fatal(err)
	}
	checkFixedFixture(t, dir, probeIndexed, code)
}

func TestFixedRestore(t *testing.T) {
	const dir = "examples/race"
	fn := loadTestPackage(t, dir).Func("Restore")
	src, err := compileFixedSetup(fn)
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

// TestCompiledChannelSchedules records the scheduling semantics a compiled
// channel operation must match. The saved plan needs its own build
// because its constructor and state are private to the example.
func TestCompiledChannelSchedules(t *testing.T) {
	const dir = "examples/selectcase"
	src := probeChannels
	files := map[string]string{}
	addExamplePlan(t, dir, files)
	pkg := loadTestPackage(t, dir)
	addManagedReference(t, dir, files, pkg.Func("JobResult"), pkg.Func("QueuedResult"), pkg.Func("Stream"))
	bin := buildMachineTest(t, dir, src, files)
	t.Log(requireTest(t, dir, bin, "TestChannelSchedules"))
}

func TestFixedChannel(t *testing.T) {
	const dir = "examples/selectcase"
	runProbes(t, dir, []modelProbe{
		modelGraph("Stream", 22, 34, 13, 122),
		modelGraph("JobResult", 18, 32, 16, 39),
		modelGraph("QueuedResult", 20, 33, 16, 39),
	})
}
