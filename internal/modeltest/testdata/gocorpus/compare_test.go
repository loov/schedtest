package main

import (
	"errors"
	"testing"

	"github.com/loov/schedtest"
)

func compareProgram(t *testing.T, optional bool, setup func(*schedtest.Scenario)) {
	t.Helper()
	// Go's stack and garbage collector tests run large loops without
	// scheduling points. Keep finite bounds even for those programs.
	cfg := schedtest.ModelConfig{
		Interpret: true, FreshGlobals: true,
		MaxCallDepth: 1 << 14, MaxInstructions: 1 << 26, MaxHeapWords: 1 << 27,
	}
	m, err := cfg.Compile(setup)
	if err != nil {
		unsupported(t, optional, err)
	}
	st, err := m.Explore(schedtest.Options{})
	if errors.As(err, new(schedtest.Limitation)) {
		unsupported(t, optional, err)
	}
	if err != nil {
		t.Fatalf("Go passed, interpreter failed: %v", err)
	}
	if !st.Complete || st.Runs == 0 {
		t.Fatalf("inconclusive search: %+v", st)
	}
}

func unsupported(t *testing.T, optional bool, err error) {
	t.Helper()
	if optional {
		t.Skip(err)
	}
	t.Fatal(err)
}
