// Package symcheck holds the settings of the symmetry test that the tests and
// benchmarks of this module change. Searches read them throughout
// exploration and verification. Set them before starting any searches
// and wait for every concurrent search to return before changing them.
// Disabling the test can hide a failure, so these settings stay internal.
package symcheck

// States is the number of states up to which a search with Symmetry tests every
// one. Then it tests one in two, and half as many again whenever the number of
// states doubles. Zero turns the test off.
var States = 300

// Fault makes the reduction wrong in one way, so that a test can tell whether a
// search notices.
var Fault int

// The kinds of Fault.
const (
	Scan  = iota + 1 // merge although a step names the lanes in order
	Ref              // leave references to a lane out of its key
	Index            // take every number for one without a lane
	Skip             // skip a worker whose state differs
)
