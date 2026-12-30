package schedtest

import (
	_ "embed"
	"strings"
	"testing"
)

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

func TestCompiledLocalCase(t *testing.T) {
	// Require the source diagnostics from fixed generation separately.
	// Run can use managed frames for both of these cases.
	setups := loadTestPackage(t, caseDir).Func("frameCases").AnonFuncs
	if len(setups) != 2 {
		t.Fatal("expected two frame cases")
	}
	for _, setup := range setups {
		if _, err := compileFixedSetup(setup); err == nil || !strings.Contains(err.Error(), "local_test.go:") {
			t.Errorf("%s: missing fixed layout diagnostic: %v", setup, err)
		}
	}
}
