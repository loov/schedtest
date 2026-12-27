package schedtest

import (
	"fmt"
	"strings"
	"testing"
)

func TestFixedCaseChannelSSA(t *testing.T) {
	const dir = "internal/ssac/testdata/caseinput"
	t.Run("Boundary", func(t *testing.T) {
		studyRun(t, dir, "go", "test", "-count=1", "-run", "^Test(ChannelSize|PipeShared)$", ".")
	})
	pkg := studyPackage(t, dir)
	t.Run("Alias", func(t *testing.T) {
		if _, err := studyFixed(pkg.Func("ChannelAlias")); err == nil || !strings.Contains(err.Error(), "channel.go:") {
			t.Fatal(err)
		}
	})
	for _, name := range []string{"Pipe", "Drain"} {
		t.Run(name, func(t *testing.T) {
			code, err := studyFixed(pkg.Func(name))
			if err != nil {
				t.Fatal(err)
			}
			code = fmt.Appendf(code, "\nvar setupSSA = %s\nvar expectedSSA = expected%s\nvar casesSSA = pipes\n", name, name)
			runFixedStudy(t, dir, dir+"/check.txt", code, true)
		})
	}
	t.Run("QueueHistory", func(t *testing.T) {
		code, err := studyFixed(pkg.Func("QueueHistory"))
		if err != nil {
			t.Fatal(err)
		}
		compareFixedStudy(t, dir, "queuehistory", code)
	})
	t.Run("History", func(t *testing.T) {
		const model = "internal/modeltest"
		fn := studyPackage(t, model).Func("TestChannelWaitHistory").AnonFuncs[0]
		code, err := studyFixed(fn)
		if err != nil {
			t.Fatal(err)
		}
		checkFixedStudy(t, model, "casechannel", code)
	})
}
