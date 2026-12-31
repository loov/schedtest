//go:build cgo && !schedtest_ssa

package foreign

import (
	"testing"

	"github.com/loov/schedtest"
)

func TestMain(*testing.M) { schedtest.CompiledTestMain(nil) }
