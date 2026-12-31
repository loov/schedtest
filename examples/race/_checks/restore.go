package race

import (
	"errors"
	"strings"
	"testing"

	st "github.com/loov/schedtest"
	"github.com/loov/schedtest/native"
)

func checkCompiled(t *testing.T) {
	m := machineSSA()
	_, nativeErr := native.Explore(t, Restore, st.Options{Exhaustive: true})
	var original *st.Failure
	if !errors.As(nativeErr, &original) || st.Schedule(original.Path) != "1,0" {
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
	for _, opts := range []st.Options{{}, {Compact: true, Audit: true}, {Exhaustive: true}, {Reduction: st.ReductionPartialOrder, Verify: true}, {Reduction: st.ReductionDynamicOrder, Verify: true}, {Reduction: st.ReductionDPOR, Verify: true}} {
		_, err := m.Explore(opts)
		var failure *st.Failure
		if !errors.As(err, &failure) || st.Schedule(failure.Path) != "1,0" {
			t.Fatal(opts, err)
		}
		_, err = m.Explore(st.Options{Schedule: st.Schedule(failure.Reproducer())})
		if !errors.As(err, &failure) || st.Schedule(failure.Path) != "1,0" {
			t.Fatal(err)
		}
	}
	if _, err := m.Explore(st.Options{Schedule: "0,1"}); err != nil {
		t.Fatal(err)
	}
}
