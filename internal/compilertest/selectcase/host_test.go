//go:build !schedtest_ssa

package selectcase

import (
	"embed"
	"os"
	"testing"

	"github.com/loov/schedtest/internal/fixturetest"
)

//go:embed _layout/*.go
var layouts embed.FS

func TestMain(*testing.M) {
	// Replacing a return with a panic can leave a second exit after
	// the defer. Executing the machine cannot detect unreachable code.
	if err := os.Setenv("GOFLAGS", os.Getenv("GOFLAGS")+" -vet=unreachable"); err != nil {
		panic(err)
	}
	fixturetest.Main(fixturetest.Layouts(layouts))
}
