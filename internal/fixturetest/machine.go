//go:build schedtest_ssa

package fixturetest

import (
	st "github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/fixturetest/fixtureargs"
)

// Machine binds all checks for one specialized layout to the same pair of
// factories. Each check starts with fresh machine and package state.
type Machine[S comparable] struct {
	Fixed func() st.Machine[S]
	Model func(st.ModelConfig) (st.Machine[st.ModelState], error)
}

func (m Machine[S]) Graph(want fixtureargs.Graph) GraphCheck[S] {
	return GraphCheck[S]{
		Fixed: m.Fixed, Model: m.Model, Expected: want,
		CallbackSlots: st.CallbackSlots, EntryLabel: st.EntryLabel,
	}
}

func (m Machine[S]) Lanes(want fixtureargs.Lanes, swapIndex func(error) int) Lanes[S] {
	return Lanes[S]{Machine: m, Lanes: want, SwapIndex: swapIndex}
}

func (m Machine[S]) Replay(want fixtureargs.Replay) Replay[S] {
	return Replay[S]{Machine: m, Replay: want}
}

func (m Machine[S]) Fault(bad int, held func(S) bool) Fault[S] {
	return Fault[S]{Machine: m, Bad: bad, Held: held}
}
