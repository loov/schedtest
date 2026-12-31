//go:build schedtest_ssa

package modeltest

import (
	"errors"
	"slices"
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/fixturetest"
)

func aliasFault[S comparable](t *testing.T, m schedtest.Machine[S]) schedtest.ModelPanic {
	t.Helper()
	_, err := m.Explore(schedtest.Options{Schedule: "0"})
	fault, ok := errors.AsType[schedtest.ModelPanic](err)
	if !ok || m.Check(m.Resume(m.Initial, schedtest.Choice{})) != fault {
		t.Fatal(err)
	}
	return fault
}

func probeAliasPanic[S comparable](pair fixturetest.Machine[S]) probeChecks {
	check := func(t *testing.T) {
		aliasFault(t, pair.Snapshot())
	}

	compare := func(t *testing.T) {
		want := aliasFault(t, pair.Snapshot())
		for _, cfg := range []schedtest.ModelConfig{{}, {Mode: schedtest.ModelCompare}} {
			ref, err := pair.Managed(cfg)
			if err != nil {
				t.Fatal(cfg, err)
			}
			if got := aliasFault(t, schedtest.Machine[schedtest.ModelState](ref)); got != want {
				t.Fatalf("%v: %#v != %#v", cfg, got, want)
			}
		}
	}
	return probeChecks{check, compare}
}

func escapedPanic(t *testing.T, m explorable, schedule string) *schedtest.Failure {
	t.Helper()
	_, err := m.Explore(schedtest.Options{Schedule: schedule})
	var f *schedtest.Failure
	var p schedtest.ModelPanic
	if !errors.As(err, &f) || !errors.As(f.Cause, &p) {
		t.Fatal(schedule, err)
	}
	return f
}

func probePanicCases[C any, S comparable](fixed func(C) (schedtest.Machine[S], error), file string, offset int, inputs []C) probeChecks {
	check := func(t *testing.T) {
		for _, n := range inputs {
			m, err := fixed(n)
			if err != nil {
				t.Fatal(n, err)
			}
			f := escapedPanic(t, m, "")
			s := m.Initial
			for _, c := range f.Path {
				s = m.Resume(s, c)
			}
			if m.Check(s) != f.Cause {
				t.Fatal(n, f, s)
			}
		}
	}

	compare := func(t *testing.T) {
		for _, n := range inputs {
			f, err := fixed(n)
			if err != nil {
				t.Fatal(n, err)
			}
			for _, cfg := range []schedtest.ModelConfig{{}, {Mode: schedtest.ModelCompare}} {
				m, err := schedtest.CompileLiteral(cfg, file, offset, n)
				if err != nil {
					t.Fatal(n, err)
				}
				a := escapedPanic(t, m, "")
				b := escapedPanic(t, f, schedtest.Schedule(a.Path))
				c := escapedPanic(t, m, schedtest.Schedule(b.Path))
				if a.Cause != b.Cause || c.Cause != b.Cause || !slices.Equal(a.Path, b.Path) || !slices.Equal(c.Path, b.Path) {
					t.Fatalf("%v: %#v %#v %#v", n, a, b, c)
				}
			}
		}
	}
	return probeChecks{check, compare}
}
