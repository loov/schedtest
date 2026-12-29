//go:build !schedtest_ssa

package setuplock

import (
	"testing"

	"github.com/loov/schedtest/internal/fixturetest"
)

func TestMain(*testing.M) { fixturetest.Main() }
