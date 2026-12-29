package schedtest

import (
	"fmt"
	"path/filepath"
	"testing"
)

func TestFixedCaseChannel(t *testing.T) {
	const dir = "internal/ssac/testdata/caseinput"
	t.Run("Boundary", func(t *testing.T) {
		runGoTests(t, dir, "TestChannelSize", "TestModelPipeShared")
	})
	pkg := loadTestPackage(t, dir)
	t.Run("Alias", func(t *testing.T) {
		setTestOverlay(t, map[string]string{})
		runGoTests(t, dir, "TestChannelAlias", "TestPipeShared")
	})
	for _, name := range []string{"Pipe", "Drain"} {
		t.Run(name, func(t *testing.T) {
			code, err := compileFixedSetup(pkg.Func(name))
			if err != nil {
				t.Fatal(err)
			}
			code = fmt.Appendf(code, "\nvar setupSSA = %s\nvar expectedSSA = expected%s\nvar casesSSA = pipes\n", name, name)
			runFixedFixture(t, dir, filepath.Join(dir, "_checks/input.go"), code, pkg.Func(name))
		})
	}
	t.Run("QueueHistory", func(t *testing.T) {
		code, err := compileFixedSetup(pkg.Func("QueueHistory"))
		if err != nil {
			t.Fatal(err)
		}
		compareFixedFixture(t, dir, "_checks/queue_history.go", code, pkg.Func("QueueHistory"))
	})
	t.Run("History", func(t *testing.T) {
		const model = "internal/modeltest"
		fn := fixtureSetup(t, loadTestPackage(t, model).Func("TestChannelWaitHistory"), "")
		code, err := compileFixedSetup(fn)
		if err != nil {
			t.Fatal(err)
		}
		checkFixedFixture(t, model, "_checks/case_channel.go", code)
	})
}
