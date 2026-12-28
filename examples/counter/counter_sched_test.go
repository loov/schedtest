// Package counter books returned items back into a warehouse. Each
// return reads the stock on hand, inspects the item and stores the stock
// plus one. The local copy of the stock survives the inspection, which
// can pause.
package counter

import "github.com/loov/schedtest"

// Stock tracks the shelf count separately from the number of returns
// processed.
type Stock struct{ OnHand, Returns int }

// ReturnItem adds one to the count read before inspection, so overlapping
// returns can lose an update.
func ReturnItem(a *schedtest.Actor, w *Stock) {
	if !a.Step("read") {
		return
	}
	onHand := w.OnHand
	if !a.Step("inspect") {
		return
	}
	if !a.Step("store") {
		return
	}
	w.OnHand = onHand + 1
	w.Returns++
}

// Recount replaces the stock on hand with a shelf count of 0 or 1.
func Recount(a *schedtest.Actor, w *Stock) {
	n := a.Choose("count", 2)
	if n < 0 {
		return
	}
	if !a.Step("inspect") {
		return
	}
	w.OnHand = n
}

// Returns explores two returns to the same shelf.
func Returns(s *schedtest.Scenario) {
	var w Stock
	s.Group("return", 2, func(a *schedtest.Actor) { ReturnItem(a, &w) })
	s.Predicate("lost return", func() bool { return w.Returns == 2 && w.OnHand == 1 })
	s.Predicate("both recorded", func() bool { return w.Returns == 2 && w.OnHand == 2 })
}
