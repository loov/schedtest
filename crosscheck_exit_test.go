//go:build crosscheck

package schedtest

import (
	"runtime"
	"strings"
	"testing"
)

// TestCrosscheckExit checks that a reference step that ends its goroutine
// does not pass as agreement between the modes.
func TestCrosscheckExit(t *testing.T) {
	step := func(s, in int) (int, int) { runtime.Goexit(); return s, in }
	_, err := CompileLinear(ModelConfig{}, 0, step, func(s *Scenario, h *History[int, int]) {
		s.Go("a", func(*Actor) { h.End(h.Begin(1), 1) })
	})
	if err == nil || !strings.Contains(err.Error(), "exited its goroutine") {
		t.Fatal(err)
	}
}
