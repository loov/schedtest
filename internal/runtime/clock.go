package runtime

import "math"

// A Time word counts nanoseconds either side of Go's zero Time or
// around the logical clock, two thousand years later. Reserve the top
// words for interned times beyond the clock. Comparing those IDs would
// order times by the order in which the actors computed them.
const (
	TimeSplit = 1<<58 - 1 // nine years
	TimeEpoch = TimeSplit * 2
	LastTime  = math.MaxInt64 - 1<<32
	LastClock = LastTime - TimeEpoch
)
