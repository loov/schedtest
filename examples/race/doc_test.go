package race

import (
	"testing"

	"github.com/loov/schedtest"
)

func TestReplayPrefix(t *testing.T) {
	if stats := newPageHits().Test(t, schedtest.WithOptions(schedtest.Options{Schedule: "0,1,0,1"})); stats.Complete || stats.Steps != 4 {
		t.Fatal(stats)
	}
}
