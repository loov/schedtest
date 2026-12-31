//go:build schedtest_ssa

package fixturetest

import (
	"errors"
	"slices"
	"testing"

	"github.com/loov/schedtest/machine"

	st "github.com/loov/schedtest"
)

// CheckFault follows both arms of a binary choice and replays the
// failing schedule. If held is supplied, both exits must release the lock.
func CheckFault[S comparable](t *testing.T, setup Setup, snapshot func() machine.Machine[S], bad int, held func(S) bool) {
	t.Helper()
	m := Machine[S]{
		Snapshot: snapshot,
		Managed: func(cfg st.ModelConfig) (st.Compiled, error) {
			return st.ManagedFixture(cfg, setup)
		},
	}
	c := Fault[S]{Machine: m, Bad: bad, Held: held}
	t.Run("compiled", c.Check)
	t.Run("compare", c.Compare)
}

type Fault[S comparable] struct {
	Machine[S]
	Bad  int
	Held func(S) bool
}

func faultArms[S comparable](t *testing.T, m machine.Machine[S], bad int, held func(S) bool) *st.Failure {
	t.Helper()
	var failure *st.Failure
	for arm := range 2 {
		s := m.Initial
		var path []st.Choice
		for {
			label, count := m.Offer(s, 0)
			if count == 0 {
				break
			}
			c := st.Choice{Label: label}
			if count == 2 {
				c.Variant = arm
			}
			path = append(path, c)
			s = m.Resume(s, c)
		}
		if held != nil && held(s) {
			t.Fatal("still locked", path, s)
		}
		_, err := m.Explore(st.Options{Schedule: st.Schedule(path)})
		if arm == bad {
			f, ok := errors.AsType[*st.Failure](err)
			if !ok || f.Cause != m.Check(s) {
				t.Fatal(path, err)
			}
			if _, ok := errors.AsType[st.ModelPanic](f.Cause); !ok {
				t.Fatal(f)
			}
			failure = f
		} else if err != nil || m.Check(s) != nil {
			t.Fatal(path, s, err)
		}
	}
	return failure
}

func (c Fault[S]) Check(t *testing.T) {
	m := c.Snapshot()
	want := faultArms(t, m, c.Bad, c.Held)
	for _, opts := range []st.Options{{Compact: true, Audit: true}, {Reduction: st.ReductionEntry, Verify: true}, {Reduction: st.ReductionPartialOrder, Verify: true}, {Reduction: st.ReductionDynamicOrder, Verify: true}, {Reduction: st.ReductionDPOR, Verify: true}} {
		_, err := m.Explore(opts)
		got, ok := errors.AsType[*st.Failure](err)
		if !ok || got.Cause != want.Cause {
			t.Fatal(opts, got, err)
		}
	}
}

func (c Fault[S]) Compare(t *testing.T) {
	want := faultArms(t, c.Snapshot(), c.Bad, c.Held)
	for _, cfg := range []st.ModelConfig{{}, {Mode: st.ModelCompare}} {
		m, err := c.Managed(cfg)
		if err != nil {
			t.Fatal(err)
		}
		got := faultArms(t, m, c.Bad, nil)
		if got.Cause != want.Cause || !slices.Equal(got.Path, want.Path) {
			t.Fatalf("%#v != %#v", got, want)
		}
	}
}
