package main

import (
	"errors"
	"os"
	"testing"

	"github.com/loov/schedtest"
)

func TestProgram(t *testing.T) {
	m, err := (schedtest.ModelConfig{Interpret: true, FreshGlobals: true}).Compile(func(s *schedtest.Scenario) {
		s.Go("main", func(a *schedtest.Actor) { main() })
	})
	if err != nil {
		unsupported(t, err)
	}
	st, err := m.Explore(schedtest.Options{})
	if errors.As(err, new(schedtest.Limitation)) {
		unsupported(t, err)
	}
	if err != nil {
		t.Fatalf("Go passed, interpreter failed: %v", err)
	}
	if !st.Complete || st.Runs == 0 {
		t.Fatalf("inconclusive search: %+v", st)
	}
}

func unsupported(t *testing.T, err error) {
	t.Helper()
	if os.Getenv("SCHEDTEST_GO_TEST") != "" {
		t.Skip(err)
	}
	t.Fatal(err)
}
