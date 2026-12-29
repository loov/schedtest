//go:build !schedtest_ssa

package strings

import (
	"testing"

	st "github.com/loov/schedtest"
)

func TestMain(*testing.M) {
	st.CompiledTestMain([]st.TestVariant{
		{Owner: TestConfigName, Config: st.ModelConfig{Yield: []string{"strings.spin"}}},
		{Owner: TestAmbiguousBoundary, Config: st.ModelConfig{Replace: map[string]string{"strings.ToLower": "lower"}}},
		{Owner: TestAmbiguousBoundary, Config: st.ModelConfig{Reject: []string{"strings.ToLower"}}},
		{Owner: TestAmbiguousBoundary, Config: st.ModelConfig{Yield: []string{"strings.Builder.Reset"}}},
	})
}
