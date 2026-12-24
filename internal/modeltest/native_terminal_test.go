package modeltest

import (
	"testing"

	"github.com/loov/schedtest"
)

func nativeSpecInput() int   { return 1 }
func replacedSpecInput() int { return 2 }

func TestNativeSpecPanicValue(t *testing.T) {
	for _, replace := range []bool{false, true} {
		cfg := schedtest.ModelConfig{Interpret: true}
		if replace {
			cfg.Replace = map[string]string{"modeltest.nativeSpecInput": "replacedSpecInput"}
		}
		step := func(state, input int) (int, int) {
			if input == 1 {
				panic(1)
			}
			panic("1")
		}
		m, err := schedtest.CompileLinear(cfg, 0, step, func(s *schedtest.Scenario, h *schedtest.History[int, int]) {
			s.Go("actor", func(a *schedtest.Actor) { h.End(h.Begin(nativeSpecInput()), 0) })
		})
		if err != nil {
			t.Fatal(err)
		}
		_, failure := m.Explore(schedtest.Options{})
		replay, err := m.ReplayNative(t, failure)
		if err != nil || replay.Native == nil || replay.Reproduced == replace {
			t.Errorf("replace %t, reproduced %t, failure %v, native %v, err %v", replace, replay.Reproduced, failure, replay.Native, err)
		}
	}
}
