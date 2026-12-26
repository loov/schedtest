// Package snapshotprogram is replaced by the programs of the snapshot tests.
package snapshotprogram

import "github.com/loov/schedtest"

// Setup is replaced by one that runs the programs.
func Setup(*schedtest.Scenario) {}

// SetupPlain runs the reference program with panics in place of assertions.
func SetupPlain(*schedtest.Scenario) {}

// SetupCase is replaced to check the signature of a named scenario.
func SetupCase(*schedtest.Scenario, int) {}
