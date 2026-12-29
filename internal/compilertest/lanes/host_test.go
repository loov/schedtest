//go:build !schedtest_ssa

package lanes

import (
	"embed"
	"testing"

	"github.com/loov/schedtest/internal/fixturetest"
)

//go:embed _layout/*.go
var layouts embed.FS

func TestMain(*testing.M) {
	fixturetest.Main(fixturetest.WithLanes(), fixturetest.Layouts(layouts))
}
