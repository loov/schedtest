package schedtest

import (
	_ "embed"
	"fmt"
	"testing"
)

//go:embed examples/selectcase/_checks/channels.go
var probeChannels []byte

//go:embed internal/modeltest/_checks/initial_panic.go
var probeInitialPanic []byte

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
	pkg := loadTestPackage(t, dir)
	checkFixedGraph(t, dir, pkg.Func("Stream"), 22, 34, 13, 122)
	checkFixedGraph(t, dir, pkg.Func("JobResult"), 18, 32, 16, 39)
	checkFixedGraph(t, dir, pkg.Func("QueuedResult"), 20, 33, 16, 39)
}

func TestFixedInitialChannel(t *testing.T) {
	m := fixturePackage(modelDir)
	t.Run("TestSelectCannotPark", func(t *testing.T) {
		checkFixedGraph(t, modelDir, fixtureSetup(t, m(t).Func("TestSelectCannotPark"), ""), 8, 12, 5, 6)
	})
	for _, name := range []string{"TestSelectVariants", "TestNativeImplicitChoice"} {
		t.Run(name, func(t *testing.T) {
			fn := fixtureSetup(t, m(t).Func(name), "")
			code := fixedWithModel(t, fn)
			code = fmt.Appendf(code, "\nconst firstFailsSSA=%t\n", name == "TestNativeImplicitChoice")
			compareFixedFixture(t, modelDir, probeInitialPanic, code, fn)
		})
	}
}

func TestFixedNilChannel(t *testing.T) {
	m := fixturePackage(modelDir)
	t.Run("TestChannels", func(t *testing.T) {
		checkFixedGraph(t, modelDir, fixtureSetup(t, m(t).Func("TestChannels"), ""), 14, 20, 7, 12)
	})
	t.Run("TestBufferedHandoff", func(t *testing.T) {
		checkFixedGraph(t, modelDir, fixtureSetup(t, m(t).Func("TestBufferedHandoff"), "full"), 19, 30, 12, 25)
	})
}
