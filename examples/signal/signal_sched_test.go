package signal

import (
	"testing"

	"github.com/loov/schedtest"
)

//go:generate go run ../../cmd/schedgen
//schedtest:scenario Ready Result.Wait Result.Set

// TestReady covers Set signalling before and after the waiter parks.
func TestReady(t *testing.T) {
	stats := newReady().Test(t, schedtest.Options{})
	if !stats.Complete {
		t.Fatal(stats)
	}
}
