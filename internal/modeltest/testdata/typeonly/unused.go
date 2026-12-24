package typeonly

import "math"

// Gauge has an invariant the model cannot run.
//
//schedtest:invariant g.valid()
type Gauge struct{ R float64 }

func (g Gauge) valid() bool { return math.Abs(g.R) <= 1.5 }

// Panel holds a Gauge by value and may point to another.
type Panel struct {
	Main  [1]Gauge
	Spare *Gauge
}

// Link points to a Gauge but holds none.
type Link struct {
	Gauge *Gauge
	N     int
}
