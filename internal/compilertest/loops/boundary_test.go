package loops

import (
	"errors"
	"reflect"
	"testing"

	"github.com/loov/schedtest"
)

func chain(v int) int { return v*7 + 5 }

func boundary(s *schedtest.Scenario) {
	s.Go("helper", func(a *schedtest.Actor) {
		expected := false
		defer func() {
			if recover() == nil || !expected {
				panic("unexpected outcome")
			}
		}()
		v, y := 1, 2
		for i := 0; i < 5; i++ {
			if i != 1 {
				v = next(v)
			}
			v, y = y, v
			y = chain(y)
		}
		a.Step("check")
		if v != 411 || y != 14817 {
			panic("result")
		}
		expected = true
		xs := []int{1}
		_ = xs[v]
	})
}

func TestCompiledBoundary(t *testing.T) {
	type outcome struct {
		stats schedtest.Stats
		setup bool
		cause reflect.Type
	}
	run := func(cfg schedtest.ModelConfig) outcome {
		m, err := cfg.Compile(boundary)
		if err != nil {
			return outcome{setup: true, cause: reflect.TypeOf(err)}
		}
		stats, err := m.Explore(schedtest.Options{})
		var failure *schedtest.Failure
		if errors.As(err, &failure) {
			err = failure.Cause
		}
		return outcome{stats: stats, cause: reflect.TypeOf(err)}
	}
	m, err := schedtest.Compile(boundary)
	if err != nil {
		t.Fatal(err)
	}
	if stats, err := m.Explore(schedtest.Options{}); err != nil || !stats.Complete {
		t.Fatal(stats, err)
	}
	for _, depth := range []int{1, 2, 3} {
		for n := 1; n <= 95; n++ {
			cfg := schedtest.ModelConfig{MaxInstructions: n, MaxCallDepth: depth}
			got := run(cfg)
			cfg.Mode = schedtest.ModelReference
			if want := run(cfg); got != want {
				t.Fatalf("depth %d limit %d: compiled %+v reference %+v", depth, n, got, want)
			}
		}
	}
}
