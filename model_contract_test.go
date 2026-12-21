package schedtest

import (
	"testing"

	"github.com/loov/schedtest/internal/modeltest/testdata/contract"
)

// TestTypeCheckCount counts the checks of an embedded value with an
// invariant. A struct around it has the invariant method too, and a second
// check through that method would pass and fail with the first.
func TestTypeCheckCount(t *testing.T) {
	for _, tt := range []struct {
		setup func(*Scenario)
		want  int
	}{
		{func(s *Scenario) {
			v := &contract.Panel{Gauge: &contract.Gauge{}}
			s.Go("a", func(*Actor) { v.N++ })
		}, 1},
		{func(s *Scenario) {
			v := &contract.Panel{}
			s.Go("a", func(*Actor) { v.N++ })
		}, 0},
		{func(s *Scenario) {
			v := &contract.Dial{}
			s.Go("a", func(*Actor) { v.N++ })
		}, 1},
		{func(s *Scenario) {
			v := &[2]contract.Dial{}
			s.Go("a", func(*Actor) { v[1].N++ })
		}, 2},
	} {
		m, err := Compile(tt.setup)
		if err != nil {
			t.Fatal(err)
		}
		if got := len(m.model.typeChecks); got != tt.want {
			t.Errorf("%d checks, want %d", got, tt.want)
		}
	}
}
