// Package dep holds variables whose values do not come from its Go source.
package dep

import _ "embed"

// Motd is embedded.
//
//go:embed motd.txt
var Motd string

// Version and Unset can be set with -ldflags=-X.
var Version, Unset = "dev", ""

// Counter has a linkname alias in the importing test.
var Counter int
