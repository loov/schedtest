//go:build !schedtest_ssa

package clock

import (
	"testing"

	"github.com/loov/schedtest/internal/fixturetest"
)

func TestMain(*testing.M) { fixturetest.Main() }
