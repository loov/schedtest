package modeltest

import (
	"errors"
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

func traceReplacement[T any]() func() {
	var x *T
	return func() {
		x = new(T)
		if x == nil {
			panic("nil")
		}
	}
}

func TestDuplicateFieldChanges(t *testing.T) {
	type item = int
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		var replace [2]func()
		for i := range replace {
			replace[i] = traceReplacement[item]()
		}
		s.Go("replace", func(a *schedtest.Actor) {
			for range 2 {
				for _, f := range replace {
					f()
				}
				a.Step("next")
			}
			panic("stop")
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(schedtest.Options{})
	var f *schedtest.Failure
	if !errors.As(err, &f) || len(f.Events) != 3 {
		t.Fatal(err)
	}
	var report strings.Builder
	if err := f.WriteHTML(&report); err != nil {
		t.Fatal(err)
	}
	var names [2]string
	for i, e := range f.Events[:2] {
		if len(e.Changes) != 2 || e.Changes[0].Field == e.Changes[1].Field {
			t.Errorf("want two distinct fields, got %v", e.Changes)
			continue
		}
		for j, c := range e.Changes {
			if i == 0 {
				names[j] = c.Field
			} else if c.Field != names[j] {
				t.Error("name changed", c.Field, names[j])
			}
			if !strings.Contains(report.String(), ">"+c.Field+"</a> · step 2") {
				t.Error("missing last write for", c.Field)
			}
		}
	}
}

func TestLoopFieldChanges(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		var clock int
		for i := range 2 {
			x := i
			s.Go("flip", func(*schedtest.Actor) { x = 1 - x; clock++ })
		}
		s.Invariant(func() bool { return clock != 2 })
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(schedtest.Options{})
	var f *schedtest.Failure
	if !errors.As(err, &f) || len(f.Events) != 2 {
		t.Fatal(err)
	}
	fields := map[string]bool{}
	for _, e := range f.Events {
		for _, c := range e.Changes {
			fields[c.Field] = true
		}
	}
	if len(fields) != 3 || fields["clock"] {
		t.Fatal(fields)
	}
}
