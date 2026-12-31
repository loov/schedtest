package schedtest

import (
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/loov/schedtest/native"
)

// TestCompiledNilInvariant checks that the model rejects a nil
// invariant during setup like the native runner.
func TestCompiledNilInvariant(t *testing.T) {
	_, err := Compile(func(s *Scenario) {
		s.Invariant(nil)
		s.Go("idle", func(*Actor) {})
	})
	if err == nil || !strings.Contains(err.Error(), "register invariants during setup") {
		t.Fatal(err)
	}
}

// TestDefaultActorNames checks that both runners name unnamed actors by
// their position among registered actors, ignoring goroutines that setup
// starts itself.
func TestDefaultActorNames(t *testing.T) {
	setup := func(s *Scenario) {
		go func() {}()
		broken := false
		s.Go("", func(a *Actor) { a.Step("break"); broken = true })
		s.Invariant(func() bool { return !broken })
	}
	_, err := native.Explore(t, setup, Options{})
	if f, ok := err.(*Failure); !ok || !strings.Contains(f.Details, "actor0 ") {
		t.Fatalf("native: %v", err)
	}
	m, err := Compile(setup)
	if err != nil {
		t.Fatal(err)
	}
	var script Script
	script.Run("actor0")
	if _, err := script.Resolve(m); err == nil || !strings.Contains(err.Error(), "invariant") {
		t.Fatalf("interpreted: %v", err)
	}
}

// TestNativeTransition checks that Transition compares the observation
// before and after the same step and reports its registration site.
func TestNativeTransition(t *testing.T) {
	var site string
	_, err := native.Explore(t, func(s *Scenario) {
		n := 0
		s.Go("up", func(a *Actor) { a.Step("inc"); n++ })
		s.Go("down", func(a *Actor) { a.Step("dec"); n-- })
		_, file, line, _ := runtime.Caller(0)
		site = fmt.Sprintf("%s:%d", filepath.Base(file), line+2)
		Transition(s, func() int { return n }, func(before, after int) bool { return after >= before })
	}, Options{})
	if site == "" || err == nil || !strings.Contains(err.Error(), "invariant failed at "+site) || !strings.Contains(err.Error(), "dec") {
		t.Fatal(err)
	}
}
