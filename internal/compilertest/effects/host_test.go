//go:build !schedtest_ssa

package effects

import (
	"testing"

	"github.com/loov/schedtest/internal/fixturetest"
)

func TestMain(*testing.M) { fixturetest.Main(fixturetest.RequireAllSnapshots()) }
