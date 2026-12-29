//go:build schedtest_compiledonly && !schedtest_ssa

package schedtest

import "testing"

func TestMain(*testing.M) {
	CompiledTestMain([]TestVariant{
		{nativePanicPair, ModelConfig{Replace: map[string]string{"schedtest.specLeft": Replacement(specRight)}}},
		{TestPoolPolicies, ModelConfig{Pools: map[string]string{"schedtest.modelPool": Replacement(newBuffer)}}},
		{TestPoolInterleavings, ModelConfig{Pools: map[string]string{"schedtest.modelPool": ""}}},
		{rejectedBranch, ModelConfig{Reject: []string{"os.Getenv"}}},
		{rejectedBranch, ModelConfig{Reject: []string{"os.Getwd"}}},
		{TestDirectiveReplacementChain, ModelConfig{Replace: map[string]string{"schedtest.plainOperation": Replacement(lockedOperation), "schedtest.lockedOperation": Replacement(otherOperation)}}},
	})
}
