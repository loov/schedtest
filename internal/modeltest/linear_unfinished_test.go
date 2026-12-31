package modeltest

import (
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

func lostReply() int { panic("lost reply") }

// TestUnfinishedCall checks what the runners say about an actor that leaves a
// recorded call without ending it, and that a call that ends in the recovery
// still passes.
func TestUnfinishedCall(t *testing.T) {
	step := func(s, in int) (int, int) { return s + in, s + in }
	const want = "operation 0 (1) started but never ended"
	for name, tt := range map[string]struct {
		setup func(*schedtest.Scenario, *schedtest.History[int, int])
		ok    bool
	}{
		"recovered panic": {func(s *schedtest.Scenario, h *schedtest.History[int, int]) {
			s.Go("a", func(*schedtest.Actor) {
				defer func() { _ = recover() }()
				h.End(h.Begin(1), lostReply())
			})
		}, false},
		"early return": {func(s *schedtest.Scenario, h *schedtest.History[int, int]) {
			s.Go("a", func(*schedtest.Actor) { h.Begin(1) })
		}, false},
		"ends while recovering": {func(s *schedtest.Scenario, h *schedtest.History[int, int]) {
			s.Go("a", func(*schedtest.Actor) {
				id := h.Begin(1)
				defer func() { _ = recover(); h.End(id, 1) }()
				panic("lost reply")
			})
		}, true},
	} {
		for _, mode := range []schedtest.ModelMode{schedtest.ModelOptimized, schedtest.ModelReference} {
			m, err := schedtest.CompileLinear(schedtest.ModelConfig{Mode: mode}, 0, step, tt.setup)
			if err != nil {
				t.Fatal(name, err)
			}
			_, err = m.Explore(schedtest.Options{})
			if tt.ok {
				if err != nil {
					t.Errorf("%s: %v", name, err)
				}
				continue
			}
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("%s, mode %v: %v, want %q", name, mode, err, want)
				continue
			}
			if r, issue := m.ReplayNative(t, err); issue != nil || !r.Reproduced || r.Native == nil || !strings.Contains(r.Native.Error(), want) {
				t.Errorf("%s, mode %v: native replay %+v, %v", name, mode, r, issue)
			}
		}
	}
}
