//go:build !schedtest_ssa

package formatnames

import (
	"testing"

	sched "github.com/loov/schedtest"
)

func TestMain(*testing.M) { sched.CompiledTestMain(nil) }
