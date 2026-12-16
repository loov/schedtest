// Package race counts page hits from concurrent request handlers. Each
// handler reads the count, renders the page and stores the count plus
// one, so two handlers that read the same count lose a hit.
package race

import "github.com/loov/schedtest"

//go:generate go run ../../cmd/schedgen

// PageHits lets four handlers render between reading and updating a shared hit
// count.
//
//schedtest:scenario
func PageHits(s *schedtest.Scenario) {
	var hits, served int
	s.Group("handler", 4, func(a *schedtest.Actor) {
		seen := hits
		a.Step("render")
		a.Step("store")
		hits = seen + 1
		served++
	})
	// Lost updates undercount. The counter must never report more hits
	// than requests served. TestLostHit checks the undercount.
	s.Invariant(func() bool { return hits <= served })
}

// Restore puts back a saved count while a handler records two hits.
//
//schedtest:scenario
func Restore(s *schedtest.Scenario) {
	var hits int
	var recorded bool
	s.Go("restore", func(a *schedtest.Actor) { hits = 1 })
	s.Go("handler", func(a *schedtest.Actor) { hits++; hits++; recorded = true })
	s.Invariant(func() bool { return !(recorded && hits == 1) })
}
