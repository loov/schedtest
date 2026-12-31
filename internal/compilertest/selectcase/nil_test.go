package selectcase

import (
	"testing"

	"github.com/loov/schedtest"
)

func TestDisabledShared(t *testing.T) {
	checkCloseShared(t, Disabled)
}

func TestDisabled(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		m, err := schedtest.Compile(Disabled)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := m.Explore(schedtest.Options{Compact: true, Audit: true, Verify: true}); err != nil || !got.Complete || got.Runs != 2 {
			t.Fatal(got, err)
		}
	})
}
