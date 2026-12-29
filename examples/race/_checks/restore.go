package race

import (
	"errors"
	"strings"
	"testing"

	st "github.com/loov/schedtest"
)

func checkCompiled(t *testing.T) {
	m := machineSSA()
	_, nativeErr := st.Explore(t, Restore, st.Options{Exhaustive: true})
	var native *st.Failure
	if !errors.As(nativeErr, &native) || st.Schedule(native.Path) != "1,0" {
		t.Fatal(nativeErr)
	}
	for i, want := range []string{"restore", "handler"} {
		label, n := m.Offer(m.Initial, i)
		if label != want || n != 1 || !strings.HasPrefix(m.Site(m.Initial, i), want+" ./race_sched_test.go:") {
			t.Fatal(label, n, m.Site(m.Initial, i))
		}
		if a := m.Mutation.Access(&m.Initial, i); a.Unknown || a.Write != []uint64{1, 3}[i] {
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
