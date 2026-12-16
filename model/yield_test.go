package model_test

import (
	"math/bits"
	"runtime"
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/model"
)

func retryDelay(n *int) { *n++; runtime.Gosched() }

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
	for _, cfg := range []model.Config{{}, {Yield: []string{"model_test.retryDelay"}}} {
		m, err := cfg.Compile(setup)
		if err != nil {
			t.Fatal(err)
		}
		st := m.Search(t, schedtest.Options{})
		if st.Steps != 3 {
			t.Fatal(st)
		}
	}
}
