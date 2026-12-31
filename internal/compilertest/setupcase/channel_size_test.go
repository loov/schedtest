package setupcase

import (
	"testing"

	st "github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/fixturetest"
)

func groupCapacity(s *st.Scenario) {
	ch := make(chan int, 2)
	s.Group("cap", cap(ch), func(*st.Actor) {})
}

func groupLength(s *st.Scenario) {
	ch := make(chan int, 3)
	ch <- 1
	ch <- 2
	s.Group("len", len(ch), func(*st.Actor) {})
}

func TestChannelGroupSize(t *testing.T) {
	for _, setup := range []fixturetest.Setup{groupCapacity, groupLength} {
		fixturetest.Graph(t, setup, fixturetest.Expected{States: 3, Steps: 4, Runs: 2, Paths: 2})
	}
}
