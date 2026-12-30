//go:build !schedtest_ssa

package setupcase

import (
	"testing"

	"github.com/loov/schedtest/internal/fixturetest"
)

func TestMain(*testing.M) { fixturetest.Main(fixturetest.WithLanes()) }
