//go:build !schedtest_ssa

package setupcallback

import (
	"testing"

	st "github.com/loov/schedtest"
)

func TestMain(*testing.M) { st.CompiledTestMain(nil) }
