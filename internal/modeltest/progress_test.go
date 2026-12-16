package modeltest

import (
	"errors"
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

func TestEventually(t *testing.T) {
	for target := 0; target <= 3; target++ {
		m, err := schedtest.CompileCase(target, func(s *schedtest.Scenario, want int) {
			x := 0
			s.Eventually(func() bool { return x == want })
			s.Go("change", func(a *schedtest.Actor) {
				x = 1
				a.Step("between")
				x = 2
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		_, err = m.Explore(schedtest.Options{})
		if target <= 2 {
			if err != nil {
				t.Fatal(target, err)
			}
			continue
		}
		var progress schedtest.ProgressError
		if !errors.As(err, &progress) || progress.CycleStart != -1 {
			t.Fatal(err)
		}
		_, err = m.Explore(schedtest.Options{Schedule: schedtest.Schedule(err.(*schedtest.Failure).Path)})
		if !errors.As(err, &progress) {
			t.Fatal(err)
		}
	}
}

func TestEventuallyReadOnly(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		x := 0
		s.Go("run", func(a *schedtest.Actor) { x++ })
		s.Eventually(func() bool { x++; return true })
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(schedtest.Options{})
	if err == nil || !strings.Contains(err.Error(), "changed shared state") {
		t.Fatal(err)
	}
}

type counters struct{ Total, Free int }

func badDecrement(s *schedtest.Scenario) {
	count := counters{3, 3}
	s.Go("take", func(a *schedtest.Actor) { count.Free -= 1 + a.Choose("amount", 2) })
	schedtest.Transition(s, func() counters { return count }, func(a, b counters) bool {
		return a.Total == b.Total && a.Free-b.Free <= 1
	})
}

func TestTransition(t *testing.T) {
	m, err := schedtest.Compile(badDecrement)
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range []schedtest.Options{{Auto: true}, {Seed: 7}, {Schedule: "0,0.1"}} {
		_, err = m.Explore(o)
		var violation schedtest.Violation
		if !errors.As(err, &violation) || !strings.Contains(string(violation), "progress_test.go") {
			t.Fatal(err)
		}
	}
	_, err = schedtest.Explore(t, badDecrement, schedtest.Options{})
	if err == nil || !strings.Contains(err.Error(), "progress_test.go") {
		t.Fatal(err)
	}
}
