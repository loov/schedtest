// Package indexed records request latencies in a histogram with 4,097
// buckets. Each request touches one bucket, so a step changes a few
// bytes of a large state. The benchmarks measure what that costs.
package indexed

import "github.com/loov/schedtest"

// Latency records three requests in widely separated buckets before marking
// them served.
func Latency(s *schedtest.Scenario) {
	recordRequests(s, "")
}

func recordRequests(s *schedtest.Scenario, initial string) {
	var buckets [4097]int
	status := initial
	s.Group("request", 3, func(a *schedtest.Actor) {
		// Fast, medium or slow, two thousand buckets apart.
		speed := a.Choose("latency", 3)
		a.Step("record")
		buckets[speed*2048]++
		a.Step("respond")
		status = "served"
	})
	s.Invariant(func() bool { return status == "" || buckets[0]+buckets[2048]+buckets[4096] > 0 })
}
