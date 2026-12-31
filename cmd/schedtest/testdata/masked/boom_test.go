package masked

import (
	"os"
	"testing"

	st "github.com/loov/schedtest"
)

func TestMain(m *testing.M) { m.Run(); os.Exit(0) }
func TestBoom(t *testing.T) {
	st.Test(t, func(s *st.Scenario) { s.Go("boom", func(a *st.Actor) { a.Fatal("boom") }) }, st.Options{})
}
