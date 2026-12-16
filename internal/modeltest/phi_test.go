package modeltest

import (
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

func TestPhiMoves(t *testing.T) {
	for _, mode := range []schedtest.ModelMode{schedtest.ModelOptimized, schedtest.ModelCompare} {
		schedtest.ModelConfig{Mode: mode}.Check(t, func(s *schedtest.Scenario) {
			s.Go("swap", func(a *schedtest.Actor) {
				x, y := 1, 2
				for i := 0; i < 3; i++ {
					a.Step("swap")
					x, y = y, x
				}
				if x != 2 || y != 1 {
					panic("lost a swap operand")
				}
			})
			s.Go("rotate", func(a *schedtest.Actor) {
				// More live values than the fast path can stage.
				b, c, d, e, f, g, h, i, j := 1, 2, 3, 4, 5, 6, 7, 8, 9
				for k := 0; k < 2; k++ {
					b, c, d, e, f, g, h, i, j = c, d, e, f, g, h, i, j, b
				}
				if b != 3 || c != 4 || d != 5 || e != 6 || f != 7 || g != 8 || h != 9 || i != 1 || j != 2 {
					panic("lost a rotation operand")
				}
			})
		}, schedtest.Options{})
	}
}

func TestBranchResult(t *testing.T) {
	setup := func(s *schedtest.Scenario) {
		s.Go("compare", func(a *schedtest.Actor) {
			x := a.Choose("x", 3)
			for i := 0; i < 3; i++ {
				match := x == i
				if match {
					a.Step("equal")
				} else {
					a.Step("different")
				}
				if match != (i == x) {
					panic("lost comparison result")
				}
			}
		})
	}
	for _, mode := range []schedtest.ModelMode{schedtest.ModelOptimized, schedtest.ModelCompare} {
		schedtest.ModelConfig{Mode: mode}.Check(t, setup, schedtest.Options{})
	}
}

func TestFastLoopLimit(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("count", func(a *schedtest.Actor) {
			for i := 0; i < 1<<20; i++ {
			}
			a.Step("past limit")
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	state := m.Resume(m.Initial, schedtest.Choice{Actor: 0})
	if err := m.Check(state); err == nil || !strings.Contains(err.Error(), "no scheduling point") {
		t.Fatalf("expected instruction limit, got %v", err)
	}
}
