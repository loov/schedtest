package schedtest

import (
	"strings"
	"testing"
)

func TestFixedProgressSSA(t *testing.T) {
	const dir = "internal/ssac/testdata/progress"
	t.Run("Boundary", func(t *testing.T) {
		studyRun(t, dir, "go", "test", "-count=1", "-run", "^TestProgress$", ".")
	})
	pkg := studyPackage(t, dir)
	for _, name := range []string{"Duplicate", "WriteTrigger", "WriteResponse"} {
		t.Run(name, func(t *testing.T) {
			if _, err := studyFixed(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "program.go:") {
				t.Fatal(err)
			}
		})
	}
	const model = "internal/modeltest"
	tests := studyPackage(t, model)
	for _, name := range []string{"TestEventuallyReadOnly", "TestEventuallyRejectsNotification"} {
		t.Run(name, func(t *testing.T) {
			if _, err := studyFixed(tests.Func(name).AnonFuncs[0]); err == nil || !strings.Contains(err.Error(), "progress_test.go:") {
				t.Fatal(err)
			}
		})
	}
	for _, name := range []string{"TestReplayNativeChecks", "TestMutableGlobalRace"} {
		t.Run(name, func(t *testing.T) {
			compareFixedStudy(t, model, "progress", fixedWithModel(t, tests.Func(name).AnonFuncs[0]))
		})
	}
	t.Run("Case", func(t *testing.T) {
		code, err := studyFixed(tests.Func("TestEventually").AnonFuncs[0])
		if err != nil {
			t.Fatal(err)
		}
		checkFixedStudy(t, model, "eventually", code)
	})
}
