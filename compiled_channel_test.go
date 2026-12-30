package schedtest

import (
	_ "embed"
	"fmt"
	"testing"
)

//go:embed internal/modeltest/_checks/initial_panic.go
var probeInitialPanic []byte

func TestFixedInitialChannel(t *testing.T) {
	m := fixturePackage(modelDir)
	for _, name := range []string{"TestSelectVariants", "TestNativeImplicitChoice"} {
		t.Run(name, func(t *testing.T) {
			fn := fixtureSetup(t, m(t).Func(name), "")
			code := fixedWithModel(t, fn)
			code = fmt.Appendf(code, "\nconst firstFailsSSA=%t\n", name == "TestNativeImplicitChoice")
			compareFixedFixture(t, modelDir, probeInitialPanic, code, fn)
		})
	}
}

func TestFixedChannelGraphs(t *testing.T) {
	runModelProbes(t, []modelProbe{
		modelGraph("TestSelectCannotPark", 8, 12, 5, 6),
		modelGraph("TestChannels", 14, 20, 7, 12),
		{"TestBufferedHandoff", "TestBufferedHandoff", "full", graph(19, 30, 12, 25)},
	})
}

//go:embed internal/modeltest/_checks/case_channel.go
var probeCaseChannel []byte

func TestFixedCaseChannelHistory(t *testing.T) {
	fn := fixtureSetup(t, loadTestPackage(t, modelDir).Func("TestChannelWaitHistory"), "")
	code, err := compileFixedSetup(fn)
	if err != nil {
		t.Fatal(err)
	}
	checkFixedFixture(t, modelDir, probeCaseChannel, code)
}
