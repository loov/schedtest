// Package command defines the exchange between test binaries and schedtest.
package command

// Record identifies the failing test, the schedule that reached it and the
// failure to expect on replay.
type Record struct {
	Package, Test, Schedule, Cause string
}
