package variants

import (
	"image"

	st "github.com/loov/schedtest"
)

type foreign = image.Point
type Point struct{ X, Y int }

type nested struct {
	Coords [1]foreign
	Local  Point
	Choice option[Point]
}

func nestedValue(s *st.Scenario, x nested) {
	s.Go("value", func(a *st.Actor) {
		a.Choose("pick", x.Coords[0].X+x.Local.Y+x.Choice.Count)
	})
}

func nestedLinear(s *st.Scenario, h *st.History[int, int], x *nested) {
	s.Go("linear", func(a *st.Actor) {
		n := x.Coords[0].X + x.Local.Y + x.Choice.Count
		h.End(h.Begin(n), n)
		a.Choose("pick", n)
	})
}
