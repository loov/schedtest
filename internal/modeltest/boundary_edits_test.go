//go:build schedtest_compiledonly && !schedtest_ssa

package modeltest

import (
	"bytes"
	"os"
	"strings"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/modeltest/testdata/snapshotprogram"
)

func (v *testVariants) overlay(owner any, path string, src []byte) {
	v.add(owner, schedtest.ModelConfig{Overlay: map[string][]byte{path: src}})
}

// Read the host sources in the same working directory as the tests.
// A changed byte, including one in a diagnostic, changes the variant.
func (v *testVariants) edits() error {
	files := map[string][]byte{}
	for _, name := range []string{"contract_test.go", "invariant_test.go", "lockorder_test.go", "case_overlay_test.go", "testdata/snapshotprogram/program.go", "shifted_setup_test.go", "contract_snapshotstates_test.go", "locker_test.go", "contract_reduce_test.go", "testdata/contract/lower.go", "loading_test.go"} {
		src, err := os.ReadFile(name)
		if err != nil {
			return err
		}
		files[name] = src
	}
	for _, group := range []struct {
		owner any
		path  string
		cases []sourceEdit
	}{
		{TestContractLoadErrors, "contract_test.go", contractLoadErrorsCases()},
		{TestAssertLoadErrors, "contract_test.go", assertLoadErrorsCases()},
		{TestOldLoadErrors, "contract_test.go", oldLoadErrorsCases()},
		{TestEnsuresGuardedField, "contract_test.go", ensuresGuardedFieldCases()},
		{TestTypeInvariantLoadErrors, "invariant_test.go", typeInvariantLoadErrorsCases()},
		{TestLockOrderLoadErrors, "lockorder_test.go", lockOrderLoadErrorsCases()},
	} {
		for _, edit := range group.cases {
			v.overlay(group.owner, group.path, bytes.Replace(files[group.path], []byte(edit.before), []byte(edit.after), 1))
		}
	}
	for _, cases := range [][]loadCase{
		directiveNamesCases(), directiveTextCases(), invariantReceiverCases(), contractLineDirectiveCases(),
		ensuresGuardedFormsCases(), assertUnreachableCases(), lockOrderClassesCases(),
	} {
		for _, tc := range cases {
			const file = "contract_test.go"
			v.overlay(loadWith, file, []byte(string(files[file])+"\n"+tc.code))
		}
	}
	for _, cfg := range layoutConfigs(files["case_overlay_test.go"]) {
		v.add(checkCaseLayout, cfg)
		v.add(checkLinearLayout, cfg)
		v.add(TestHistoryOverlayLayout, cfg)
	}
	signatureConfigs(files["testdata/snapshotprogram/program.go"], func(_ string, cfg schedtest.ModelConfig) { v.add(snapshotprogram.SetupCase, cfg) })
	v.add(snapshotprogram.Setup, copiedActorConfig())
	const moved = "shifted_setup_test.go"
	for _, tc := range shiftedSetups() {
		src := files[moved]
		v.overlay(tc.setup, moved, src)
		v.overlay(tc.setup, moved, []byte(strings.Replace(string(src), tc.before, strings.Repeat("\n", tc.lines)+tc.before, 1)))
	}
	for _, cfg := range promotedSetups(files[moved]) {
		v.add(secondOwner{}.setup(), cfg)
	}
	const states = "contract_snapshotstates_test.go"
	v.overlay(TestSnapshotStates, states, files[states])
	v.overlay(TestSnapshotStates, states, bytes.ReplaceAll(files[states], []byte("//schedtest:"), []byte("//")))
	v.overlay(TestLockerLoads, "locker_test.go", files["locker_test.go"])
	replace := func(owner any, file, before, after string) {
		v.overlay(owner, file, bytes.Replace(files[file], []byte(before), []byte(after), 1))
	}
	replace(TestContractWithoutEffect, "contract_reduce_test.go", "\t//schedtest:assert g.quiet()", "\t// g.quiet()")
	replace(TestEnsuresGuardedElsewhere, "testdata/contract/lower.go", "ok || !g.Unlimited", "ok || g.high >= 0")
	replace(TestOverlaySourceLine, "loading_test.go", "original source line", "edited source line")
	v.add(TestOverlayNotLoaded, schedtest.ModelConfig{Overlay: map[string][]byte{"b.go": nil, "a.go": nil}})
	plainReadPrograms(func(_, plain, marked string, _ bool) {
		const file = "testdata/guarded/guarded.go"
		v.overlay(TestEnsuresPlainRead, file, []byte(plain))
		v.overlay(TestEnsuresPlainRead, file, []byte(marked))
	})
	_, err := misuseMutation().Run(func(cfg schedtest.ModelConfig) (schedtest.Stats, error) {
		v.add(TestModelMisuseMutation, cfg)
		return schedtest.Stats{}, nil
	})
	return err
}
