package samefile

import (
	"testing"

	"github.com/loov/schedtest"
)

func good(*schedtest.Actor) {}
func bad(*schedtest.Actor)  { panic("ran the literal") }

// Give both functions the same file and line even after gofmt.
//
//line setup_test.go:10:1
func func1(s *schedtest.Scenario) { s.Go("named", good) }

//line setup_test.go:10:1
var setup = func(s *schedtest.Scenario) { s.Go("literal", bad) }

func TestSameSite(t *testing.T) {
	for i, fn := range []func(*schedtest.Scenario){func1, setup} {
		m, err := schedtest.Compile(fn)
		if err != nil {
			t.Fatal(err)
		}
		_, err = m.Explore(schedtest.Options{})
		if (err != nil) != (i == 1) {
			t.Errorf("case %d: %v", i, err)
		}
	}
}
