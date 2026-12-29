//go:build !schedtest_ssa

package structcase

import (
	"embed"
	"testing"

	"github.com/loov/schedtest/internal/fixturetest"
)

//go:embed _layout/*.go
var layouts embed.FS

func TestMain(*testing.M) {
	fixturetest.Layouts(layouts)
	fixturetest.Main(
		fixturetest.Frame(DeferredBounds, deferredBounds),
		fixturetest.Frame(DeferredDivide, divideResult),
		fixturetest.Frame(DeferPanic, deferredExit),
		fixturetest.Frame(DeferredReceivePanic, receiveResult),
		fixturetest.Frame(RecoverBool, reportFault),
		fixturetest.Frame(RecoveredResult, recoverResult),
	)
}
