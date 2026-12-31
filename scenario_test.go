package schedtest

import (
	"strings"
	"testing"

	"github.com/loov/schedtest/internal/search"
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
	_, err := search.RunScenario(t, func(r *search.Scheduler) { r.Scenario = true; setup(&Scenario{r}) }, Options{})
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
