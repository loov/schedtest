//go:build !schedtest_ssa

package schedtest

import (
	"fmt"
	"os"
	"testing"
)

var crossVariant func() TestVariant

func TestMain(*testing.M) {
	variants := []TestVariant{
		{overlayExample, missingOverlay()},
		{nativePanicPair, ModelConfig{Replace: map[string]string{"schedtest.specLeft": Replacement(specRight)}}},
		{TestPoolPolicies, ModelConfig{Pools: map[string]string{"schedtest.modelPool": Replacement(newBuffer)}}},
		{TestPoolInterleavings, ModelConfig{Pools: map[string]string{"schedtest.modelPool": ""}}},
		{rejectedBranch, ModelConfig{Reject: []string{"os.Getenv"}}},
		{rejectedBranch, ModelConfig{Reject: []string{"os.Getwd"}}},
		{TestDirectiveReplacementChain, ModelConfig{Replace: map[string]string{"schedtest.plainOperation": Replacement(lockedOperation), "schedtest.lockedOperation": Replacement(otherOperation)}}},
	}
	if crossVariant != nil {
		variants = append(variants, crossVariant())
	}
	for _, tc := range []struct {
		owner any
		edit  SourceMutation
	}{
		{overlayExample, changedResult()},
		{limitExample, deeperRecursion()},
	} {
		cfg, err := tc.edit.Config()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		variants = append(variants, TestVariant{tc.owner, cfg})
	}
	CompiledTestMain(variants)
}
