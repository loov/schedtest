package modeltest

import (
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

func TestLargeMapKey(t *testing.T) {
	_, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("", func(*schedtest.Actor) {
			_ = make(map[[1025][1024]int]bool)
		})
	})
	if err == nil || !strings.Contains(err.Error(), "map keys") || !strings.Contains(err.Error(), "map_limits_test.go:") {
		t.Fatalf("expected key limit error, got %v", err)
	}
}
