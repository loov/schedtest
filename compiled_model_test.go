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

// Link a group of model tests once. Every check still runs in a fresh
// process so writes to package variables cannot affect a later check.
func runModelProbes(t *testing.T, probes []modelProbe) {
	t.Helper()
	pkg := loadTestPackage(t, modelDir)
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
		addFixtureSource(t, modelDir, files, prefix+"layout", append(src, modelFactory(fn)...).Bind(prefix))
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
		addManagedReference(t, modelDir, files, refs...)
	}
	bin := driver.build(t, modelDir, pkg.Pkg.Name(), files)
	for i, probe := range probes {
		t.Run(probe.name, func(t *testing.T) { runChecks(t, modelDir, bin, probe.owner, ids[i]) })
	}
}
