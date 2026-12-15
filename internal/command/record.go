// Package command defines the exchange between test binaries and schedtest.
package command

type Record struct {
	Package, Test, Schedule, Cause string
}
