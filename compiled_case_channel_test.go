package schedtest

import (
	"fmt"
	"testing"
)

func TestFixedCaseChannel(t *testing.T) {
	const dir = "internal/ssac/testdata/caseinput"
	t.Run("Boundary", func(t *testing.T) {
		runTestCommand(t, dir, "go", "test", "-count=1", "-run", "^Test(ChannelSize|ModelPipeShared)$", ".")
	})
	pkg := loadTestPackage(t, dir)
	t.Run("Alias", func(t *testing.T) {
		setTestOverlay(t, map[string]string{})
		runTestCommand(t, dir, "go", "test", "-count=1", "-run", "^Test(ChannelAlias|PipeShared)$", ".")
	})
	for _, name := range []string{"Pipe", "Drain"} {
		t.Run(name, func(t *testing.T) {
			code, err := compileFixedSetup(pkg.Func(name))
			if err != nil {
				t.Fatal(err)
			}
			code = fmt.Appendf(code, "\nvar setupSSA = %s\nvar expectedSSA = expected%s\nvar casesSSA = pipes\n", name, name)
			runFixedFixture(t, dir, dir+"/check.txt", code, true)
		})
	}
	t.Run("QueueHistory", func(t *testing.T) {
		code, err := compileFixedSetup(pkg.Func("QueueHistory"))
		if err != nil {
			t.Fatal(err)
		}
		compareFixedFixture(t, dir, "queuehistory", code)
	})
	t.Run("History", func(t *testing.T) {
		const model = "internal/modeltest"
		fn := loadTestPackage(t, model).Func("TestChannelWaitHistory").AnonFuncs[0]
		code, err := compileFixedSetup(fn)
		if err != nil {
			t.Fatal(err)
		}
		checkFixedFixture(t, model, "casechannel", code)
	})
}
