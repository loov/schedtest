//go:build !schedtest_ssa

package loopvar

import (
	"testing"

	"github.com/loov/schedtest"
)

func TestMain(*testing.M) { schedtest.CompiledTestMain(nil) }
