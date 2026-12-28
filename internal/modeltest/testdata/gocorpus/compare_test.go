package main

import (
	"errors"
	"os"
	"testing"

	"github.com/loov/schedtest"
)

func compareProgram(t *testing.T, optional bool, setup func(*schedtest.Scenario), options ...func(*schedtest.ModelConfig)) {
	t.Helper()
	// Go's stack and garbage collector tests run large loops without
	// scheduling points. Keep finite bounds even for those programs.
	cfg := schedtest.ModelConfig{
		FreshGlobals: true,
		MaxCallDepth: 1 << 14, MaxInstructions: 1 << 26, MaxHeapWords: 1 << 27,
	}
	for _, apply := range options {
		apply(&cfg)
	}
	run := func(t *testing.T) {
		runProgram(t, optional, setup, cfg)
		if len(cfg.Pools) != 0 {
			reuse := cfg
			reuse.ReusePools = true
			runProgram(t, optional, setup, reuse)
		}
	}
	if os.Getenv("SCHEDTEST_CORPUS_COMPILED") == "1" {
		schedtest.RunTestWithVariants(t, []schedtest.ModelConfig{cfg}, run)
	} else {
		cfg.Interpret = true
		run(t)
	}
}

func runProgram(t *testing.T, optional bool, setup func(*schedtest.Scenario), cfg schedtest.ModelConfig) {
	t.Helper()
	m, err := cfg.Compile(setup)
	if err != nil {
		unsupported(t, optional, err)
	}
	st, err := m.Explore(schedtest.Options{})
	if errors.As(err, new(schedtest.Limitation)) {
		unsupported(t, optional, err)
	}
	if err != nil {
		t.Fatalf("Go passed, model failed: %v", err)
	}
	if !st.Complete || st.Runs == 0 {
		t.Fatalf("inconclusive search: %+v", st)
	}
}

func unsupported(t *testing.T, optional bool, err error) {
	t.Helper()
	if optional {
		// Preserve the typed distinction across the compiled child
		// boundary. A testing skip alone carries only a message.
		if os.Getenv("SCHEDTEST_CORPUS_REPORT") != "" {
			outcome := "rejected"
			if errors.As(err, new(schedtest.Limitation)) {
				outcome = "model-limit"
			}
			name := ".skip-" + os.Getenv("SCHEDTEST_CORPUS_COMPILED") + "-" + t.Name()
			if e := os.WriteFile(name, []byte(outcome+"\n"+err.Error()), 0600); e != nil {
				t.Fatal(e)
			}
		}
		t.Skip(err)
	}
	t.Fatal(err)
}

// Only selected table tests use this replacement. Their callbacks run to
// completion and an assertion fails the entire comparison.
func sequentialSubtests(cfg *schedtest.ModelConfig) {
	cfg.Replace = map[string]string{"testing.T.Run": schedtest.Replacement(runSubtest)}
}

func runSubtest(_ *testing.T, _ string, f func(*testing.T)) bool {
	f(new(testing.T))
	return true
}

func discardPool(cfg *schedtest.ModelConfig) {
	cfg.Pools = map[string]string{"io.blackHolePool": schedtest.Replacement(newDiscardBuffer)}
}

func newDiscardBuffer() any {
	b := make([]byte, 8192)
	return &b
}
