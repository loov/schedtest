//go:build schedtest_ssa

package fixturetest

import (
	"errors"
	"slices"
	"testing"

	"github.com/loov/schedtest"
)

// CheckFault follows both arms of a binary choice and replays the
// failing schedule. If held is supplied, both exits must release the lock.
func CheckFault[S comparable](t *testing.T, setup Setup, snapshot func() schedtest.Machine[S], bad int, held func(S) bool) {
	t.Helper()
	m := Machine[S]{
		Snapshot: snapshot,
		Managed: func(cfg schedtest.ModelConfig) (schedtest.Machine[schedtest.ModelState], error) {
			return schedtest.ManagedFixture(cfg, setup)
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

func faultArms[S comparable](t *testing.T, m schedtest.Machine[S], bad int, held func(S) bool) *schedtest.Failure {
	t.Helper()
	var failure *schedtest.Failure
	for arm := range 2 {
		s := m.Initial
		var path []schedtest.Choice
		for {
			label, count := m.Offer(s, 0)
			if count == 0 {
				break
			}
			c := schedtest.Choice{Label: label}
			if count == 2 {
				c.Variant = arm
			}
			path = append(path, c)
			s = m.Resume(s, c)
		}
		if held != nil && held(s) {
			t.Fatal("still locked", path, s)
		}
		_, err := m.Explore(schedtest.Options{Schedule: schedtest.Schedule(path)})
		if arm == bad {
			f, ok := errors.AsType[*schedtest.Failure](err)
			if !ok || f.Cause != m.Check(s) {
				t.Fatal(path, err)
			}
			if _, ok := errors.AsType[schedtest.ModelPanic](f.Cause); !ok {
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
	for _, opts := range []schedtest.Options{{Compact: true, Audit: true}, {Reduction: schedtest.ReductionEntry, Verify: true}, {Reduction: schedtest.ReductionPartialOrder, Verify: true}, {Reduction: schedtest.ReductionDynamicOrder, Verify: true}, {Reduction: schedtest.ReductionDPOR, Verify: true}} {
		_, err := m.Explore(opts)
		got, ok := errors.AsType[*schedtest.Failure](err)
		if !ok || got.Cause != want.Cause {
			t.Fatal(opts, got, err)
		}
	}
}

func (c Fault[S]) Compare(t *testing.T) {
	want := faultArms(t, c.Snapshot(), c.Bad, c.Held)
	for _, cfg := range []schedtest.ModelConfig{{}, {Mode: schedtest.ModelCompare}} {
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
