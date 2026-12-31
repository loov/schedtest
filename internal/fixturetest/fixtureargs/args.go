// Package fixtureargs defines the expectations shared by the compiler tests
// and their generated fixtures. It has no dependency on schedtest, so the
// tests in schedtest itself can construct these values.
package fixtureargs

type Graph struct {
	States, Steps, Runs, Paths, Extra int
	Panics                            int // paths ending in a model panic
	CrosscheckSteps                   int // override the step budget for the managed reference
}

type Counts struct {
	States, Steps, Reduced, Edges int
}

type Lanes struct {
	States, Steps, Reduced, Edges int
	Runs, Paths                   int
	ManagedCounts                 Counts // nonzero when the snapshot merges additional states
	RejectedSwap                  int
}

type Replay struct {
	Passing, Schedules []string
	Invariant          bool
}
