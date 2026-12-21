package typeonly

// Gauge has an invariant the model cannot run.
//
//schedtest:invariant g.R <= 1.5
type Gauge struct{ R float64 }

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
