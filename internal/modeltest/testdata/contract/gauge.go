// Package contract carries contracts that modeltest loads as a dependency.
package contract

import "sync"

// Gauge tracks a level and the highest level it reached.
//
//schedtest:invariant g.level <= g.high
type Gauge struct {
	mu        sync.Mutex
	level     int
	high      int
	Unlimited bool
}

// Raise adds by to the level.
//
//schedtest:requires by > 0
func (g *Gauge) Raise(by int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	//schedtest:snapshot before = g.level
	g.level += by
	//schedtest:assert g.level == before+by
	g.high = max(g.high, g.level)
}

// Skew breaks the invariant.
func (g *Gauge) Skew() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.level = g.high + 1
}

// Panel and Dial have the invariant method of the Gauge they embed.
type Panel struct {
	*Gauge
	N int
}

type Dial struct {
	Gauge
	N int
}

// Rack has an invariant that looks at one of its slots by position.
//
//schedtest:invariant r.Slots[2] != 1 || r.Slots[0]+r.Slots[1] != 0
type Rack struct{ Slots []int }
