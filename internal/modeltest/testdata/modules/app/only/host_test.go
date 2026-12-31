//go:build !schedtest_ssa

package only

import (
	"testing"

	"github.com/loov/schedtest"
)

func TestMain(*testing.M) { schedtest.CompiledTestMain(nil) }
