package example

import (
	"testing"

	st "github.com/loov/schedtest"
)

func TestOther(t *testing.T) { t.Fatal("unselected test") }
func BenchmarkRun(b *testing.B) {
	st.RunBenchmark(b, func(b *testing.B) {
		b.Run("case.1", func(b *testing.B) {
			st.Check(b, func(s *st.Scenario) {
				s.Go("worker", func(a *st.Actor) { a.Fatal("broken") })
			}, st.Options{})
		})
	})
}
