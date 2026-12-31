package schedtest

import (
	"strings"
	"testing"

	"github.com/loov/schedtest/internal/search"
)

// TestScriptOrder checks that a script reports what a search finds first:
// Eventually before a response.
func TestScriptOrder(t *testing.T) {
	m, err := Compile(func(s *Scenario) {
		var n int
		s.Go("a", func(a *Actor) { a.Step("x"); n++ })
		s.Eventually(func() bool { return n > 1 })
		s.LeadsTo("close", func() bool { return n == 0 }, func() bool { return n > 1 })
	})
	if err != nil {
		t.Fatal(err)
	}
	_, want := m.Explore(Options{})
	var script Script
	script.Run("a")
	_, got := script.Execute(m, true)
	f, ok := want.(*Failure)
	if !ok || got == nil || search.FailureSignature(got.(*Failure).Cause) != search.FailureSignature(f.Cause) || strings.Contains(got.Error(), "close") {
		t.Errorf("got %v, want %v", got, want)
	}
}

// TestNativeEventuallyPanic checks that the reference run of a native replay
// evaluates Eventually, so it reproduces a panic there.
func TestNativeEventuallyPanic(t *testing.T) {
	m, err := Compile(func(s *Scenario) {
		var n int
		s.Go("a", func(a *Actor) { a.Step("x"); n++ })
		s.Eventually(func() bool {
			if n == 1 {
				panic("eventually")
			}
			return false
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	_, failure := m.Explore(Options{})
	if r, err := m.ReplayNative(t, failure); err != nil || !r.Reproduced {
		t.Errorf("reproduced %v: %v\nreference %v\nnative %v\nmodel %v", r.Reproduced, err, r.Reference, r.Native, failure)
	}
}
