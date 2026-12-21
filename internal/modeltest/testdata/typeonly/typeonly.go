// Package typeonly declares a type that a scenario can use without
// calling any function of the package.
package typeonly

// Pair holds two equal numbers.
//
//schedtest:invariant p.A == p.B
type Pair struct{ A, B int }
