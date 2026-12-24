package tags

import (
	"testing"

	"github.com/loov/schedtest"
)

// TestTags compares the interpreter's file selection with the test
// binary's, including when go test overrides a flag in GOFLAGS.
func TestTags(t *testing.T) {
	m, err := schedtest.CompileCase(value(), func(s *schedtest.Scenario, want int) {
		s.Go("read", func(*schedtest.Actor) {
			if value() != want {
				panic("interpreter loaded a different file")
			}
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, failure := m.Explore(schedtest.Options{}); failure != nil {
		t.Fatal(failure)
	}
}
