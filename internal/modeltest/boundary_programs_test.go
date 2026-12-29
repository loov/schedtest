//go:build schedtest_compiledonly && !schedtest_ssa

package modeltest

import (
	"github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/modeltest/testdata/snapshotprogram"
)

// Enumerate the same inputs as the tests, including their random seeds.
// The expected outcomes stay in the tests.
func (v *testVariants) programs() {
	add := func(cfg schedtest.ModelConfig) { v.add(snapshotprogram.Setup, cfg) }
	directive := func(_ string, shared bool, program string) { add(directiveConfig(shared, program)) }
	pair := func(shared bool, a, b string) {
		add(directiveConfig(shared, a))
		add(directiveConfig(shared, b))
	}
	sourceImportIdentityPrograms(directive)
	snapshotActsPrograms(directive)
	directiveLocksPrograms(directive)
	directiveStartsPrograms(func(name string, shared bool, program, _ string) { directive(name, shared, program) })
	directiveWaitsPrograms(func(name string, shared bool, program, _ string) { directive(name, shared, program) })
	directiveLocalPrograms(func(name, program string) { directive(name, true, program) })
	directiveStaysPrograms(func(_ string, shared bool, programs [2]string, _ bool) { pair(shared, programs[0], programs[1]) })
	directiveInsidePrograms(pair)
	directiveCanPrograms(func(name, program, _ string) { directive(name, false, program) })
	snapshotDeferredPrograms(func(name, program, _ string) { directive(name, false, program) })
	directiveReplacedPrograms(func(_ string, shared bool, program string) { add(replacedDirective(shared, program)) })
	directiveLocksTablePrograms(func(_ string, shared bool, plain, marked, _ string, _ bool) { pair(shared, plain, marked) })
	for seed := range lockSeeds {
		marked, plain, _, _, _ := lockPrograms(seed)
		pair(false, marked, plain)
		pair(true, marked, plain)
	}
	marked, written, plain := snapshotSteps()
	for _, shared := range []bool{false, true} {
		add(snapshotConfig(shared, snapshotCases))
		add(snapshotConfig(shared, wrongSnapshots()))
		add(stepConfig(shared, marked))
	}
	add(stepConfig(false, plain))
	add(stepConfig(true, written))
	snapshotFailurePrograms(func(_, _ string, cfg schedtest.ModelConfig) { add(cfg) })
	for part := range snapshotParts {
		for i := range snapshotModes {
			g, group, _ := randomSnapshot(part, i)
			marked, plain := g.configs(group)
			add(marked)
			v.add(snapshotprogram.SetupPlain, plain)
		}
	}
}
