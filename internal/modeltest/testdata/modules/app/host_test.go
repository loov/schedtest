//go:build !schedtest_ssa

package app

import (
	"testing"

	st "github.com/loov/schedtest"
)

func TestMain(*testing.M) {
	st.CompiledTestMain([]st.TestVariant{
		{Owner: TestReplace, Config: st.ModelConfig{Replace: map[string]string{"dep.Check": "fakeCheck"}}},
		{Owner: TestReplace, Config: st.ModelConfig{Replace: map[string]string{"plain.Double": "fakeDouble"}}},
	})
}
