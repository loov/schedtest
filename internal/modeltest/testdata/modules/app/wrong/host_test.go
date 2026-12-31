//go:build !schedtest_ssa

package wrong

import (
	"testing"

	"github.com/loov/schedtest"
)

func TestMain(*testing.M) { schedtest.CompiledTestMain(nil) }
