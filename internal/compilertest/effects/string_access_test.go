package effects

import (
	"testing"

	"github.com/loov/schedtest"
)

func sliceStringRead(s *schedtest.Scenario) {
	buf := []byte{'a'}
	var out string
	s.Go("reader", func(a *schedtest.Actor) { out = string(buf) })
	s.Go("writer", func(a *schedtest.Actor) { buf[0] = 'b' })
	_ = out
}

func runeStringRead(s *schedtest.Scenario) {
	buf := []rune{'a', 'b'}
	var out string
	s.Go("reader", func(a *schedtest.Actor) { out = string(buf[1:]) })
	s.Go("writer", func(a *schedtest.Actor) { buf[1] = 'c' })
	_ = out
}

func TestCompiledStringAccess(t *testing.T) {
	for _, setup := range []func(*schedtest.Scenario){sliceStringRead, runeStringRead} {
		for _, shared := range []bool{false, true} {
			m, err := (schedtest.ModelConfig{SharedMemory: shared}).Compile(setup)
			if err != nil {
				t.Fatal(err)
			}
			for _, reduction := range []schedtest.Reduction{schedtest.ReductionPartialOrder, schedtest.ReductionDynamicOrder, schedtest.ReductionDPOR} {
				stats, err := m.Explore(schedtest.Options{Reduction: reduction, Verify: true})
				if err != nil || !stats.Complete {
					t.Errorf("%v: %+v, %v", reduction, stats, err)
				}
			}
		}
	}
}
