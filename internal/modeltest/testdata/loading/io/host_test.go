//go:build !schedtest_ssa

package io

import (
	"testing"

	"github.com/loov/schedtest"
)

func TestMain(*testing.M) {
	schedtest.CompiledTestMain([]schedtest.TestVariant{
		{Owner: TestSentinelCollision, Config: schedtest.ModelConfig{Sentinels: []string{"io.EOF"}}},
	})
}
