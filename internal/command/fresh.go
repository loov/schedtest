package command

import "sync/atomic"

// fresh counts the running minimizations.
var fresh atomic.Int32

// SearchFresh makes searches ignore the replay flag until the caller calls
// done. An input minimizer runs one search per candidate, and the schedule in
// the flag belongs to a single case, usually the one the test searches after
// minimizing. The count covers the whole process, so with a replay flag a
// search in a parallel test ignores the flag too while an input is minimized.
func SearchFresh() (done func()) {
	fresh.Add(1)
	return func() { fresh.Add(-1) }
}

// Fresh reports whether searches ignore the replay flag.
func Fresh() bool { return fresh.Load() > 0 }
