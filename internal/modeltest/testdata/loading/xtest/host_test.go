//go:build !schedtest_ssa

package xtest_test

import (
	"testing"

	"github.com/loov/schedtest"
)

func TestMain(*testing.M) { schedtest.CompiledTestMain(nil) }
