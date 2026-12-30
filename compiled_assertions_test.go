package schedtest

import (
	"testing"
)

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
	runModelProbes(t, []modelProbe{
		{"TestEventuallyReadOnly", "TestEventuallyReadOnly", "", fixedProbe("ReadOnly", "changed shared state")},
		{"TestEventuallyRejectsNotification", "TestEventuallyRejectsNotification", "", fixedProbe("ReadOnly", "condition operation in read-only check")},
		{"TestReplayNativeChecks", "TestReplayNativeChecks", "", pairedProbe("Progress", false)},
		{"TestMutableGlobalRace", "TestMutableGlobalRace", "", pairedProbe("Progress", false)},
		{"TestReplayNativeStutter", "TestReplayNativeStutter", "", pairedProbe("Progress", true)},
		{"Case", "TestEventually", "", fixedProbe("Eventually")},
	})
}
