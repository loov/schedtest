package modeltest

import (
	"math/bits"
	"runtime"
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

// retryDelay counts one retry and yields twice, so replacing it with a
// single scheduling point changes the step count.
func retryDelay(n *int) { *n++; runtime.Gosched(); runtime.Gosched() }

// TestYield checks the step count with and without a configured yield helper
// and verifies math/bits results.
func TestYield(t *testing.T) {
	setup := func(s *schedtest.Scenario) {
		s.Go("", func(*schedtest.Actor) {
			var n int
			retryDelay(&n)
			runtime.Gosched()
			hi, lo := bits.Mul64(1<<63, 3)
			if hi != 1 || lo != 1<<63 || bits.LeadingZeros32(uint32(hi)) != 31 || bits.RotateLeft8(1, -1) != 128 {
				panic("bits")
			}
		})
	}
	for steps, cfg := range map[int]schedtest.ModelConfig{4: {}, 3: yieldConfig()} {
		m, err := cfg.Compile(setup)
		if err != nil {
			t.Fatal(err)
		}
		st := m.Search(t, schedtest.Options{})
		if st.Steps != steps {
			t.Fatal(cfg.Yield, st)
		}
	}
}

func yieldConfig() schedtest.ModelConfig {
	return schedtest.ModelConfig{Yield: []string{"modeltest.retryDelay"}}
}

func lanePause() { panic("ran the original helper") }

var laneControls = []schedtest.ModelConfig{
	{Yield: []string{"modeltest.lanePause"}},
	{Reject: []string{"modeltest.lanePause"}},
}

func TestLaneControl(t *testing.T) {
	for _, cfg := range laneControls {
		cfg.MaxInstructions = 10000 // exercise managed lane analysis
		m, err := cfg.Compile(func(s *schedtest.Scenario) {
			rows := make([]int, 2)
			s.Group("work", 2, func(a *schedtest.Actor) {
				rows[a.Index()]++
				lanePause()
			})
			schedtest.Lanes(s, 0, rows)
		})
		if err != nil {
			t.Fatal(err)
		}
		stats, err := m.Explore(schedtest.Options{Symmetry: true})
		if len(cfg.Reject) > 0 {
			if err == nil || !strings.Contains(err.Error(), "unexpected call to modeltest.lanePause") {
				t.Errorf("expected a rejected call, got %v", err)
			}
		} else if err != nil || !stats.Complete {
			t.Error(stats, err)
		}
	}
}
