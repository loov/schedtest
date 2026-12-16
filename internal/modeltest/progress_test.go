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
