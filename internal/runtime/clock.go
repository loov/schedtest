package runtime

import (
	_ "embed"
	"math"
	"strings"
)

// A Time word counts nanoseconds either side of Go's zero Time or
// around the logical clock, two thousand years later. Reserve the top
// words for interned times beyond the clock. Comparing those IDs would
// order times by the order in which the actors computed them.
const (
	TimeEpoch = InstantSplit * 2
	LastTime  = math.MaxInt64 - 1<<32
	LastClock = LastTime - TimeEpoch
)

//go:embed instant.go
var instantSource string

// InstantDeclarations gives standalone snapshots the same arithmetic
// as the linked runtime. Keep instant.go self-contained and prefix all
// its package declarations with Instant so snapshots can coexist.
func InstantDeclarations(name string) string {
	_, body, _ := strings.Cut(instantSource, "package runtime")
	return strings.ReplaceAll(body, "Instant", name)
}
