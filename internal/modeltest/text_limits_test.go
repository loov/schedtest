package modeltest

import (
	"errors"
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

// A larger heap still has the same limit on one slice.
func TestStringSliceLimit(t *testing.T) {
	cfg := schedtest.ModelConfig{MaxHeapWords: 2 << 20}
	for i := range 4 {
		m, err := schedtest.CompileCaseWithConfig(cfg, i, func(s *schedtest.Scenario, i int) {
			s.Go("split", func(*schedtest.Actor) {
				const n = 1<<20 + 2
				switch i {
				case 0:
					_ = strings.Split(strings.Repeat(",", n-1), ",")
				case 1:
					_ = strings.SplitN(strings.Repeat(",", n-1), ",", n)
				case 2:
					_ = strings.Fields(strings.Repeat("a ", n))
				case 3:
					_ = strings.SplitN(strings.Repeat("a", n), ",", n)
				}
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := m.Explore(schedtest.Options{}); !errors.As(err, new(schedtest.Limitation)) {
			t.Errorf("case %d: want slice limit, got %v", i, err)
		}
	}
}
