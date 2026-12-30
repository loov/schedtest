package schedtest

import (
	"fmt"
	"testing"

	"golang.org/x/tools/go/ssa"
)

// A probe names a setup directly or identifies the test and optional
// table row containing its literal.
type modelProbe struct {
	name, owner, row string
	checks           machineChecks
}

func runModelProbes(t *testing.T, probes []modelProbe) {
	t.Helper()
	runProbes(t, modelDir, probes)
}

// Link a group of model tests once. Every check still runs in a fresh
// process so writes to package variables cannot affect a later check.
func runProbes(t *testing.T, dir string, probes []modelProbe) {
	t.Helper()
	pkg := loadTestPackage(t, dir)
	files := map[string]string{}
	var driver fixtureDriver
	var refs []*ssa.Function
	ids := make([][]string, len(probes))
	for i, probe := range probes {
		fn := pkg.Func(probe.owner)
		if fn == nil {
			t.Fatalf("%s: missing owner %s", probe.name, probe.owner)
		}
		if probe.row != "" || len(fn.Params) != 1 || !scenarioPointer(fn.Params[0].Type()) {
			fn = fixtureSetup(t, fn, probe.row)
		}
		src, err := fixtureTemplate(fn, nil)
		if err != nil {
			t.Fatalf("%s: %v", probe.name, err)
		}
		prefix := fmt.Sprintf("probe%d_", i)
		addFixtureSource(t, dir, files, prefix+"layout", append(src, modelFactory(fn)...).Bind(prefix))
		var compare bool
		ids[i], compare = driver.bind(prefix, probe.checks)
		if compare {
			refs = append(refs, fn)
		}
		if len(ids[i]) == 0 {
			t.Fatalf("%s: no checks", probe.name)
		}
	}
	if len(refs) > 0 {
		addManagedReference(t, dir, files, refs...)
	}
	bin := driver.build(t, dir, pkg.Pkg.Name(), files)
	for i, probe := range probes {
		t.Run(probe.name, func(t *testing.T) { runChecks(t, dir, bin, probe.owner, ids[i]) })
	}
}

func graph(states, steps, runs, paths int) machineChecks {
	return machineChecks{graph: graphCheck(states, steps, runs, paths, 0)}
}

// Use the original test or setup name as the subtest name.
func modelGraph(owner string, states, steps, runs, paths int) modelProbe {
	return modelProbe{owner, owner, "", graph(states, steps, runs, paths)}
}

func TestFixedInline(t *testing.T) {
	runModelProbes(t, []modelProbe{
		modelGraph("TestNarrowIntegers", 1, 1, 1, 1),
		modelGraph("TestLiveRegisters", 7, 8, 2, 2),
		modelGraph("TestPhiMoves", 9, 13, 5, 5),
		modelGraph("TestBranchResult", 11, 13, 3, 3),
		modelGraph("TestRegisterInputs", 4, 5, 2, 2),
		modelGraph("TestNonblockingSelect", 8, 12, 5, 6),
		{"TestBufferedHandoff", "TestBufferedHandoff", "empty", graph(12, 18, 7, 11)},
		modelGraph("TestIndependentSlots", 26, 54, 29, 90),
		modelGraph("TestPlainActors", 26, 54, 29, 90),
		{"TestDependencies", "TestDependencies", "channel", graph(11, 17, 7, 11)},
		modelGraph("TestAliasMethod", 1, 1, 1, 1),
		modelGraph("TestProtectedMemory", 8, 12, 5, 6),
		modelGraph("TestClosureRelocation", 3, 3, 1, 1),
		modelGraph("TestIntegralConstants", 1, 1, 1, 1),
		modelGraph("unusedLogCallback", 1, 1, 1, 1),
	})
}
