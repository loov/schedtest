// Package fixtureargs defines the expectations shared by the compiler tests
// and their generated fixtures. It has no dependency on schedtest, so the
// tests in schedtest itself can construct these values.
package fixtureargs

type Graph struct{ States, Steps, Runs, Paths, Extra int }

type Lanes struct {
	States, Steps, Reduced, Edges int
	DropLiteral                   bool
	RejectedSwap                  int
}

type Replay struct {
	Passing, Schedules []string
}
