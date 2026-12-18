package modeltest

import (
	"context"
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

// customContext is a user context type the model cannot see inside.
type customContext struct{ context.Context }

// TestCustomParentContext checks that deriving from a user context type fails
// loudly instead of silently losing the parent's values and cancellation.
func TestCustomParentContext(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		parent := customContext{context.Background()}
		s.Go("", func(*schedtest.Actor) {
			ctx, cancel := context.WithCancel(parent)
			defer cancel()
			_ = ctx
		})
	})
	if err == nil {
		_, err = m.Explore(schedtest.Options{})
	}
	if err == nil || !strings.Contains(err.Error(), "custom context parent") {
		t.Fatal(err)
	}
}
