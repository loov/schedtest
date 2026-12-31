package race

import (
	"errors"
	"strings"
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/native"
)

func checkCompiled(t *testing.T) {
	m := machineSSA()
	_, nativeErr := native.Explore(t, Restore, schedtest.Options{Exhaustive: true})
	var original *schedtest.Failure
	if !errors.As(nativeErr, &original) || schedtest.Schedule(original.Path) != "1,0" {
		t.Fatal(nativeErr)
	}
	for i, want := range []string{"restore", "handler"} {
		label, n := m.Offer(m.Initial, i)
		if label != want || n != 1 || !strings.HasPrefix(m.Site(m.Initial, i), want+" ./race_sched_test.go:") {
			t.Fatal(label, n, m.Site(m.Initial, i))
		}
		if a := m.Mutation.Access(&m.Initial, i); a.Unknown || a.Write == 0 {
			t.Fatal(i, a)
		}
	}
	for _, opts := range []schedtest.Options{{}, {Compact: true, Audit: true}, {Exhaustive: true}, {Reduction: schedtest.ReductionPartialOrder, Verify: true}, {Reduction: schedtest.ReductionDynamicOrder, Verify: true}, {Reduction: schedtest.ReductionDPOR, Verify: true}} {
		_, err := m.Explore(opts)
		var failure *schedtest.Failure
		if !errors.As(err, &failure) || schedtest.Schedule(failure.Path) != "1,0" {
			t.Fatal(opts, err)
		}
		_, err = m.Explore(schedtest.Options{Schedule: schedtest.Schedule(failure.Reproducer())})
		if !errors.As(err, &failure) || schedtest.Schedule(failure.Path) != "1,0" {
			t.Fatal(err)
		}
	}
	if _, err := m.Explore(schedtest.Options{Schedule: "0,1"}); err != nil {
		t.Fatal(err)
	}
}
