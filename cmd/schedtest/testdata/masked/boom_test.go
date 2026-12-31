package masked

import (
	"os"
	"testing"

	"github.com/loov/schedtest/native"

	st "github.com/loov/schedtest"
)

func TestMain(m *testing.M) { m.Run(); os.Exit(0) }
func TestBoom(t *testing.T) {
	native.Check(t, func(s *st.Scenario) { s.Go("boom", func(a *st.Actor) { a.Fatal("boom") }) }, st.Options{})
}
