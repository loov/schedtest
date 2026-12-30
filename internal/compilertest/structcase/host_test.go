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
	fixturetest.Main(fixturetest.Layouts(layouts))
}
