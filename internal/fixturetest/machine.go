//go:build schedtest_ssa

package fixturetest

import (
	"github.com/loov/schedtest/machine"

	st "github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/fixturetest/fixtureargs"
)

// Machine binds all checks for one typed snapshot to the same pair of
// factories. Each check starts with fresh machine and package state.
type Machine[S comparable] struct {
	Snapshot func() machine.Machine[S]
	Managed  func(st.ModelConfig) (st.Compiled, error)
}

func (m Machine[S]) Graph(want fixtureargs.Graph) GraphCheck[S] {
	return GraphCheck[S]{Machine: m, Expected: want}
}

func (m Machine[S]) Lanes(want fixtureargs.Lanes) Lanes[S] {
	return Lanes[S]{Machine: m, Lanes: want}
}

func (m Machine[S]) Replay(want fixtureargs.Replay) Replay[S] {
	return Replay[S]{Machine: m, Replay: want}
}
