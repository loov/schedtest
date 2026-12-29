//go:build !schedtest_ssa

package io

import (
	"testing"

	st "github.com/loov/schedtest"
)

func TestMain(*testing.M) {
	st.CompiledTestMain([]st.TestVariant{
		{Owner: TestSentinelCollision, Config: st.ModelConfig{Sentinels: []string{"io.EOF"}}},
	})
}
