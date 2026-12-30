package schedtest

import (
	_ "embed"
	"fmt"
	"testing"
)

//go:embed internal/modeltest/_checks/eventually.go
var probeEventually []byte

//go:embed internal/modeltest/_checks/progress.go
var probeProgress []byte

//go:embed internal/modeltest/_checks/read_only.go
var probeReadOnly []byte

func TestFixedFormat(t *testing.T) {
	runModelProbes(t, []modelProbe{
		{"Errno", "TestGoBehavior", "fmt formats an errno with its verb", graph(1, 1, 1, 1)},
		{"WrongVerb", "TestGoBehavior", "fmt names a named type in a verb error", graph(1, 1, 1, 1)},
		{"Extra", "TestGoBehavior", "fmt names a named type without a verb", graph(1, 1, 1, 1)},
	})
}

func TestFixedScript(t *testing.T) {
	tests := fixturePackage(modelDir)
	for _, name := range []string{"TestScriptPredicates", "TestScriptInitialPredicate", "TestScriptGeneratedPredicate", "TestScriptEntryLabel", "TestAmbiguousNames"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(fixtureSetup(t, tests(t).Func(name), "")); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestFixedProgress(t *testing.T) {
	tests := fixturePackage(modelDir)
	for _, tc := range []struct{ name, misuse string }{
		{"TestEventuallyReadOnly", "changed shared state"},
		{"TestEventuallyRejectsNotification", "condition operation in read-only check"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, err := compileFixedSetup(fixtureSetup(t, tests(t).Func(tc.name), ""))
			if err != nil {
				t.Fatal(err)
			}
			code = fmt.Appendf(code, "\nconst misuseSSA = %q\n", tc.misuse)
			checkFixedFixture(t, modelDir, probeReadOnly, code)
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
			fn := fixtureSetup(t, tests(t).Func(tc.name), "")
			code := fixedWithModel(t, fn)
			code = fmt.Appendf(code, "\nconst stutterSSA = %t\n", tc.stutter)
			compareFixedFixture(t, modelDir, probeProgress, code, fn)
		})
	}
	t.Run("Case", func(t *testing.T) {
		code, err := compileFixedSetup(fixtureSetup(t, tests(t).Func("TestEventually"), ""))
		if err != nil {
			t.Fatal(err)
		}
		checkFixedFixture(t, modelDir, probeEventually, code)
	})
}
