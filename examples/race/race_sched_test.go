// Package race counts page hits from concurrent request handlers. Each
// handler reads the count, renders the page and stores the count plus
// one, so two handlers that read the same count lose a hit.
package race

import "github.com/loov/schedtest"

// PageHits lets four handlers render between reading and updating a shared hit
// count.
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
	s.Predicate("all recorded", func() bool { return hits == served })
	s.Predicate("1", func() bool { return served == 4 && hits == 1 })
	s.Predicate("2", func() bool { return served == 4 && hits == 2 })
	s.Predicate("3", func() bool { return served == 4 && hits == 3 })
	s.Predicate("4", func() bool { return served == 4 && hits == 4 })
}

// Restore puts back a saved count while a handler records two hits.
func Restore(s *schedtest.Scenario) {
	var hits int
	var recorded bool
	s.Go("restore", func(a *schedtest.Actor) { hits = 1 })
	s.Go("handler", func(a *schedtest.Actor) { hits++; hits++; recorded = true })
	s.Invariant(func() bool { return !(recorded && hits == 1) })
}
