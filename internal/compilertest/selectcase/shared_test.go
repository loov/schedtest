package selectcase

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

func fatalArgs(s *schedtest.Scenario) {
	n := 3
	s.Go("fail", func(a *schedtest.Actor) {
		a.Fatalf("values %d %d", n, n+1)
	})
}

func TestModelAssertionWrites(t *testing.T) { checkAssertionWrites(t, false) }
func TestAssertionWrites(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) { checkAssertionWrites(t, true) })
}

func checkAssertionWrites(t *testing.T, compiled bool) {
	m, err := (schedtest.ModelConfig{SharedMemory: true}).Compile(fatalArgs)
	if err != nil {
		t.Fatal(err)
	}
	checks := []schedtest.Options{{}, {Reduction: schedtest.ReductionDPOR, Verify: true}}
	if compiled {
		checks = append(checks, schedtest.Options{Compact: true, Audit: true})
	}
	for _, opts := range checks {
		_, err := m.Explore(opts)
		f, ok := errors.AsType[*schedtest.Failure](err)
		if !ok || !strings.Contains(f.Cause.Error(), "values 3 4") {
			t.Fatal(err)
		}
		var labels []string
		for _, step := range f.Path {
			labels = append(labels, step.Label)
		}
		if !slices.Equal(labels, []string{"fail", "read", "read", "write", "write"}) {
			t.Fatal(labels)
		}
	}
}
