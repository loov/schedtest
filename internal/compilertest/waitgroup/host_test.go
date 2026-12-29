//go:build !schedtest_ssa

package waitgroup

import (
	"embed"
	"testing"

	"github.com/loov/schedtest/internal/fixturetest"
)

//go:embed _layout/*.go
var layouts embed.FS

func TestMain(*testing.M) {
	fixturetest.Layouts(layouts)
	fixturetest.Main()
}
