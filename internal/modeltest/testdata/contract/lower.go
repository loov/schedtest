package contract

// Lower subtracts by from the level and reports whether it did.
//
//schedtest:ensures ok || !g.Unlimited
func (g *Gauge) Lower(by int) (ok bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if by > g.level && !g.Unlimited {
		return false
	}
	g.level -= by
	return true
}
