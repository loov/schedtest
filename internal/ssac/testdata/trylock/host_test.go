//go:build !schedtest_ssa

package trylock

import (
	"testing"

	st "github.com/loov/schedtest"
)

func TestMain(*testing.M) { st.CompiledTestMain(nil) }
