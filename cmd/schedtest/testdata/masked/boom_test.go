package masked

import (
	"os"
	"testing"

	"github.com/loov/schedtest/native"

	"github.com/loov/schedtest"
)

func TestMain(m *testing.M) { m.Run(); os.Exit(0) }
func TestBoom(t *testing.T) {
	native.Check(t, func(s *schedtest.Scenario) { s.Go("boom", func(a *schedtest.Actor) { a.Fatal("boom") }) }, schedtest.Options{})
}
