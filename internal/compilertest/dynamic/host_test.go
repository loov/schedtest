//go:build !schedtest_ssa

package dynamic

import (
	"testing"

	"github.com/loov/schedtest/internal/fixturetest"
)

func TestMain(*testing.M) {
	fixturetest.Main(
		fixturetest.Frame(recursiveFrames, nested),
		fixturetest.Frame(handoffFrames, receiveAt),
		fixturetest.Frame(closedFrames, receiveAt),
	)
}
