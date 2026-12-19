package modeltest

import (
	"testing"
	"time"

	"github.com/loov/schedtest"
)

// TestTimeArithmetic checks Time comparisons, Sub and the integer
// Duration methods on the logical clock.
func TestTimeArithmetic(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		s.Go("", func(*schedtest.Actor) {
			start := time.Now()
			time.Sleep(1500 * time.Millisecond)
			now := time.Now()
			d := now.Sub(start)
			if d != 1500*time.Millisecond || d.Milliseconds() != 1500 || d.Microseconds() != 1500000 || d.Nanoseconds() != 1500000000 {
				panic("wrong duration")
			}
			if !now.After(start) || start.After(now) || !start.Equal(start) || now.Equal(start) {
				panic("wrong order")
			}
			if start.Compare(now) != -1 || now.Compare(start) != 1 || now.Compare(now) != 0 {
				panic("wrong compare")
			}
		})
	}, schedtest.Options{})
}
