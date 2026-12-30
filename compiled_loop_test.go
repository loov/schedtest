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

func TestFixedInline(t *testing.T) {
	pkg := fixturePackage(modelDir)
	for _, tc := range []struct {
		name                     string
		states, steps, runs, all int
	}{
		{"TestNarrowIntegers", 1, 1, 1, 1},
		{"TestLiveRegisters", 7, 8, 2, 2},
		{"TestPhiMoves", 9, 13, 5, 5},
		{"TestBranchResult", 11, 13, 3, 3},
		{"TestRegisterInputs", 4, 5, 2, 2},
		{"TestNonblockingSelect", 8, 12, 5, 6},
		{"TestBufferedHandoff", 12, 18, 7, 11},
		{"TestIndependentSlots", 26, 54, 29, 90},
		{"TestPlainActors", 26, 54, 29, 90},
		{"TestDependencies", 11, 17, 7, 11},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := map[string]string{"TestDependencies": "channel", "TestBufferedHandoff": "empty"}[tc.name]
			checkFixedGraph(t, modelDir, fixtureSetup(t, pkg(t).Func(tc.name), row), tc.states, tc.steps, tc.runs, tc.all)
		})
	}
	t.Run("TestInlineCheck", func(t *testing.T) {
		const dir = "examples/race"
		body := loadTestPackage(t, dir).Func("TestInlineCheck")
		checkFixedGraph(t, dir, fixtureSetup(t, body, ""), 6, 8, 3, 4)
	})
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
