//go:build !schedtest_ssa

package strings

import (
	"testing"

	"github.com/loov/schedtest"
)

func TestMain(*testing.M) {
	schedtest.CompiledTestMain([]schedtest.TestVariant{
		{Owner: TestConfigName, Config: schedtest.ModelConfig{Yield: []string{"strings.spin"}}},
		{Owner: TestAmbiguousBoundary, Config: schedtest.ModelConfig{Replace: map[string]string{"strings.ToLower": "lower"}}},
		{Owner: TestAmbiguousBoundary, Config: schedtest.ModelConfig{Reject: []string{"strings.ToLower"}}},
		{Owner: TestAmbiguousBoundary, Config: schedtest.ModelConfig{Yield: []string{"strings.Builder.Reset"}}},
	})
}
