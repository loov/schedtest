//go:build schedtest_ssa

package fixturetest

import (
	st "github.com/loov/schedtest"
	"testing"
)

func Rejected(setup Setup, shared bool, reason string) {
	register(setup, shared, fixture{rejection: reason})
}

func Register[S comparable](setup Setup, shared bool, fixed func() st.Machine[S]) {
	register(setup, shared, fixture{check: func(t *testing.T, want Expected) {
		c := GraphCheck[S]{
			Fixed: fixed,
			Model: func(cfg st.ModelConfig) (st.Machine[st.ModelState], error) {
				cfg.SharedMemory = shared
				return st.ManagedFixture(cfg, setup)
			},
			Expected: want, CallbackSlots: st.CallbackSlots, EntryLabel: st.EntryLabel,
		}
		t.Run("compiled", c.Check)
		t.Run("compare", c.Compare)
	}})
}
