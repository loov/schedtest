//go:build !schedtest_ssa

package progress

import (
	"testing"

	"github.com/loov/schedtest/internal/fixturetest"
)

func TestMain(*testing.M) {
	fixturetest.Main(
		fixturetest.Frame(helperOptions, pick[int]),
	)
}
