// Package counter books returned items back into a warehouse. Each
// return reads the stock on hand, inspects the item and stores the stock
// plus one. The local copy of the stock survives the inspection, which
// can pause.
package counter

import "github.com/loov/schedtest"

//go:generate go run ../../cmd/schedgen

type Stock struct{ OnHand, Returns int }

//schedtest:actor
func ReturnItem(a *schedtest.Actor, w *Stock) {
	if !a.Step("read") {
		return
	}
	onHand := w.OnHand
	inspect(a, w)
	if !a.Step("store") {
		return
	}
	w.OnHand = onHand + 1
	w.Returns++
}

// inspect checks the returned item before it goes back on the shelf.
func inspect(a *schedtest.Actor, w *Stock) {
	if !a.Step("inspect") {
		return
	}
}

// Recount replaces the stock on hand with a shelf count of 0 or 1.
//
//schedtest:actor
func Recount(a *schedtest.Actor, w *Stock) {
	n := a.Choose("count", 2)
	if n < 0 {
		return
	}
	inspect(a, w)
	w.OnHand = n
}
