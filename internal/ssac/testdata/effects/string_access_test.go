package effects

import (
	"testing"

	st "github.com/loov/schedtest"
)

func sliceStringRead(s *st.Scenario) {
	buf := []byte{'a'}
	var out string
	s.Go("reader", func(a *st.Actor) { out = string(buf) })
	s.Go("writer", func(a *st.Actor) { buf[0] = 'b' })
	_ = out
}

func runeStringRead(s *st.Scenario) {
	buf := []rune{'a', 'b'}
	var out string
	s.Go("reader", func(a *st.Actor) { out = string(buf[1:]) })
	s.Go("writer", func(a *st.Actor) { buf[1] = 'c' })
	_ = out
}

func TestCompiledStringAccess(t *testing.T) {
	for _, setup := range []func(*st.Scenario){sliceStringRead, runeStringRead} {
		for _, shared := range []bool{false, true} {
			m, err := (st.ModelConfig{SharedMemory: shared}).Compile(setup)
			if err != nil {
				t.Fatal(err)
			}
			for _, reduction := range []st.Reduction{st.ReductionPartialOrder, st.ReductionDynamicOrder, st.ReductionDPOR} {
				stats, err := m.Explore(st.Options{Reduction: reduction, Verify: true})
				if err != nil || !stats.Complete {
					t.Errorf("%v: %+v, %v", reduction, stats, err)
				}
			}
		}

	}
}
