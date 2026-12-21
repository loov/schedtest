// Package contract carries contracts that modeltest loads as a dependency.
package contract

import "sync"

// Gauge tracks a level and the highest level it reached.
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
	g.level += by
	//schedtest:assert g.level == old(g.level)+by
	g.high = max(g.high, g.level)
}
