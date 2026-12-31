package variants

import (
	"errors"
	"testing"

	st "github.com/loov/schedtest"
)

func stop() {}

func rejectSuffix(s *st.Scenario) {
	s.Go("actor", func(a *st.Actor) {
		n := a.Choose("n", 2)
		stop()
		if n == 1 {
			panic("unreachable")
		}
	})
}

func TestRejectedSuffix(t *testing.T) {
	cfg := st.ModelConfig{Reject: []string{"variants.stop"}}
	st.RunWithVariants(t, []st.ModelConfig{cfg}, func(t *testing.T) {
		m, err := cfg.Compile(rejectSuffix)
		if err != nil {
			t.Fatal(err)
		}
		_, err = m.Explore(st.Options{Schedule: "0,0.1"})
		if _, ok := errors.AsType[st.Violation](err); !ok {
			t.Error(err)
		}
	})
}
