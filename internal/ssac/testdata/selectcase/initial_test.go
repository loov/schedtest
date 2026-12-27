package selectcase

import (
	"testing"

	st "github.com/loov/schedtest"
)

func TestInitialShared(t *testing.T) {
	checkCloseShared(t, Initial)
}

func TestCaseInitial(t *testing.T) {
	st.RunTest(t, func(t *testing.T) {
		m, err := st.Compile(Initial)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := m.Explore(st.Options{Compact: true, Audit: true, Verify: true}); err != nil || !got.Complete || got.Runs != 1 {
			t.Fatal(got, err)
		}
	})
}
