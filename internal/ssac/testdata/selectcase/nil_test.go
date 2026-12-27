package selectcase

import (
	"testing"

	st "github.com/loov/schedtest"
)

func TestDisabledShared(t *testing.T) {
	checkCloseShared(t, Disabled)
}

func TestDisabled(t *testing.T) {
	st.RunTest(t, func(t *testing.T) {
		m, err := st.Compile(Disabled)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := m.Explore(st.Options{Compact: true, Audit: true, Verify: true}); err != nil || !got.Complete || got.Runs != 2 {
			t.Fatal(got, err)
		}
	})
}
