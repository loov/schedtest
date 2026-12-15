// Package race explores concurrent writes to a shared counter.
package race

import "github.com/loov/schedtest"

//go:generate go run ../../cmd/schedgen -in actors.go -out frames.go

//schedtest:scenario
func Counter(s *schedtest.Scenario) {
	var count, writes int
	s.Group("increment", 4, func(a *schedtest.Actor) {
		a.Step("read")
		old := count
		a.Step("pause")
		a.Step("write")
		count = old + 1
		writes++
	})
	s.Invariant(func() bool { return count <= writes })
}

//schedtest:scenario
func Overwrite(s *schedtest.Scenario) {
	var x int
	var done bool
	s.Go("one", func(a *schedtest.Actor) { a.Step("write"); (x) = 1 })
	s.Go("two", func(a *schedtest.Actor) { a.Step("increment"); (x)++; (x)++; done = true })
	s.Invariant(func() bool { return !(done && x == 1) })
}
