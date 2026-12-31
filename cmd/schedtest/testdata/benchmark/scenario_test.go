package example

import (
	"testing"

	"github.com/loov/schedtest"
)

func TestOther(t *testing.T) { t.Fatal("unselected test") }
func BenchmarkRun(b *testing.B) {
	schedtest.RunBenchmark(b, func(b *testing.B) {
		b.Run("case.1", func(b *testing.B) {
			schedtest.Check(b, func(s *schedtest.Scenario) {
				s.Go("worker", func(a *schedtest.Actor) { a.Fatal("broken") })
			}, schedtest.Options{})
		})
	})
}
