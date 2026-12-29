//go:build schedtest_compiledonly && !schedtest_ssa

package modeltest

import (
	"fmt"
	"os"
	"testing"

	"github.com/loov/schedtest"
)

// All the model tests share one package boundary in the compiled-only
// audit. The child omits this file and uses the ordinary testing driver.
// Run the suite as selected, including negative tests and fuzz seeds.
func TestMain(*testing.M) {
	variants, err := declaredVariants()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	schedtest.CompiledTestMain(variants)
}

func declaredVariants() (testVariants, error) {
	sentinel, err := importedSentinel()
	if err != nil {
		return nil, err
	}
	variants := testVariants{
		{Owner: TestYield, Config: yieldConfig()},
		{Owner: TestFSSentinelAliases, Config: fsSentinels()},
		{Owner: TestImportedSentinel, Config: sentinel},
	}
	variants.configurations()
	variants.programs()
	if err := variants.edits(); err != nil {
		return nil, err
	}
	if err := variants.nativeReplay(); err != nil {
		return nil, err
	}
	return variants, nil
}
