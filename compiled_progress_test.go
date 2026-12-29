package schedtest

import (
	"fmt"
	"strings"
	"testing"
)

func TestFixedProgress(t *testing.T) {
	const dir = "internal/ssac/testdata/progress"
	t.Run("Boundary", func(t *testing.T) {
		runGoTests(t, dir, "TestProgress", "TestReadOnly", "TestModelReadOnly")
	})
	pkg := loadTestPackage(t, dir)
	for _, name := range []string{"Duplicate", "WriteArray"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "program.go:") {
				t.Fatal(err)
			}
		})
	}
	const model = "internal/modeltest"
	tests := loadTestPackage(t, model)
	for _, tc := range []struct{ name, misuse string }{
		{"TestEventuallyReadOnly", "changed shared state"},
		{"TestEventuallyRejectsNotification", "condition operation in read-only check"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, err := compileFixedSetup(fixtureSetup(t, tests.Func(tc.name), ""))
			if err != nil {
				t.Fatal(err)
			}
			code = fmt.Appendf(code, "\nconst misuseSSA = %q\n", tc.misuse)
			checkFixedFixture(t, model, "_checks/read_only.go", code)
		})
	}
	for _, tc := range []struct {
		name    string
		stutter bool
	}{
		{"TestReplayNativeChecks", false},
		{"TestMutableGlobalRace", false},
		{"TestReplayNativeStutter", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fn := fixtureSetup(t, tests.Func(tc.name), "")
			code := fixedWithModel(t, fn)
			code = fmt.Appendf(code, "\nconst stutterSSA = %t\n", tc.stutter)
			compareFixedFixture(t, model, "_checks/progress.go", code, fn)
		})
	}
	t.Run("Case", func(t *testing.T) {
		code, err := compileFixedSetup(fixtureSetup(t, tests.Func("TestEventually"), ""))
		if err != nil {
			t.Fatal(err)
		}
		checkFixedFixture(t, model, "_checks/eventually.go", code)
	})
}
