//go:build !schedtest_ssa

package app

import (
	"testing"

	"github.com/loov/schedtest"
)

func TestMain(*testing.M) {
	schedtest.CompiledTestMain([]schedtest.TestVariant{
		{Owner: TestReplace, Config: schedtest.ModelConfig{Replace: map[string]string{"dep.Check": "fakeCheck"}}},
		{Owner: TestReplace, Config: schedtest.ModelConfig{Replace: map[string]string{"plain.Double": "fakeDouble"}}},
	})
}
