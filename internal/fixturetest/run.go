//go:build schedtest_ssa

package fixturetest

import (
	"flag"
	"testing"
)

// Run selects one check by its exact positional argument. The fixture
// package may itself declare flag, so keep the import here.
func Run(t *testing.T, checks map[string]func(*testing.T)) {
	t.Helper()
	id := flag.Arg(0)
	check := checks[id]
	if flag.NArg() != 1 || check == nil {
		t.Fatalf("unknown fixture %q", id)
	}
	t.Run(id, check)
}
