package race

import (
	"testing"

	"github.com/loov/schedtest"
)

// TestReplayPrefix checks that following a four-step prefix leaves the search
// incomplete.
func TestReplayPrefix(t *testing.T) {
	schedtest.RunTest(t, func(t *testing.T) {
		opts := schedtest.Options{Schedule: "0,1,0,1"}
		got := schedtest.Check(t, PageHits, opts)
		native := schedtest.Test(t, PageHits, opts)
		if got.Complete || got.Steps != 4 || native.Steps != got.Steps {
			t.Fatal(got, native)
		}
	})
}
