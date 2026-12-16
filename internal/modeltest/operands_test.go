package modeltest

import (
	"testing"

	"github.com/loov/schedtest"
)

func combineDigits(a, b, c int) int { return 100*a + 10*b + c }

func sumNine(a, b, c, d, e, f, g, h, i int) int {
	return a + b + c + d + e + f + g + h + i
}

func TestRegisterInputs(t *testing.T) {
	for _, mode := range []schedtest.ModelMode{schedtest.ModelOptimized, schedtest.ModelCompare} {
		schedtest.ModelConfig{Mode: mode}.Check(t, func(s *schedtest.Scenario) {
			s.Go("args", func(a *schedtest.Actor) {
				x := a.Choose("digit", 2) + 1
				y := x + 3
				a.Step("resume")
				if combineDigits(y, x, y) != 101*y+10*x {
					panic("wrong register order")
				}
				if sumNine(x, y, x, y, 0, y, x, y, x) != 4*(x+y) {
					panic("wrong wide call arguments")
				}
			})
		}, schedtest.Options{})
	}
}
