package variants

import (
	"image"

	"github.com/loov/schedtest"
)

type foreign = image.Point
type Point struct{ X, Y int }

type nested struct {
	Coords [1]foreign
	Local  Point
	Choice option[Point]
}

func nestedValue(s *schedtest.Scenario, x nested) {
	s.Go("value", func(a *schedtest.Actor) {
		a.Choose("pick", x.Coords[0].X+x.Local.Y+x.Choice.Count)
	})
}

func nestedLinear(s *schedtest.Scenario, h *schedtest.History[int, int], x *nested) {
	s.Go("linear", func(a *schedtest.Actor) {
		n := x.Coords[0].X + x.Local.Y + x.Choice.Count
		h.End(h.Begin(n), n)
		a.Choose("pick", n)
	})
}
