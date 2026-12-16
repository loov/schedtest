package race

import (
	"testing"

	"github.com/loov/schedtest"
)

// TestReplayPrefix checks that following a four-step prefix leaves the search
// incomplete.
func TestReplayPrefix(t *testing.T) {
	if stats := newPageHits().Test(t, schedtest.Options{Schedule: "0,1,0,1"}); stats.Complete || stats.Steps != 4 {
		t.Fatal(stats)
	}
}
