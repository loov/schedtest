//go:build !schedtest_ssa

package xtest_test

import (
	"testing"

	st "github.com/loov/schedtest"
)

func TestMain(*testing.M) { st.CompiledTestMain(nil) }
