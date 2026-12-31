package selectcase

import (
	"testing"

	"github.com/loov/schedtest"
)

func TestInitialShared(t *testing.T) {
	checkCloseShared(t, Initial)
}

func TestCaseInitial(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		m, err := schedtest.Compile(Initial)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := m.Explore(schedtest.Options{Compact: true, Audit: true, Verify: true}); err != nil || !got.Complete || got.Runs != 1 {
			t.Fatal(got, err)
		}
	})
}
