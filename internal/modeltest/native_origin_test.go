package modeltest

import (
	"testing"

	"github.com/loov/schedtest"
)

func nativeCancelled(a *schedtest.Actor) {
	done := false
	defer func() {
		if !done {
			panic("boom")
		}
	}()
	a.Step("extra")
	done = true
}

func nativeDeferred(*schedtest.Actor) { defer func() { panic("boom") }() }

func TestNativeCancellationPanic(t *testing.T) {
	for _, cancelled := range []bool{false, true} {
		cfg := schedtest.ModelConfig{Interpret: true}
		if cancelled {
			cfg.Replace = map[string]string{"modeltest.nativeCancelled": "nativeDeferred"}
		}
		m, err := schedtest.CompileCaseWithConfig(cfg, cancelled, func(s *schedtest.Scenario, cancelled bool) {
			s.Go("actor", func(a *schedtest.Actor) {
				if cancelled {
					nativeCancelled(a)
				} else {
					nativeDeferred(a)
				}
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		_, failure := m.Explore(schedtest.Options{})
		replay, err := m.ReplayNative(t, failure)
		if err != nil || replay.Native == nil || replay.Reproduced == cancelled {
			t.Errorf("cancelled %t, reproduced %t, failure %.140v, native %.140v, err %v", cancelled, replay.Reproduced, failure, replay.Native, err)
		}
	}
}
