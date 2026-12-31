package modeltest

import (
	"testing"

	"github.com/loov/schedtest"
)

func TestSetupChildSlot(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		go func() {}()
		s.Go("first", func(a *schedtest.Actor) {
			if a.Index() != 0 {
				a.Fatal("wrong registration index")
			}
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	if id, err := m.ActorID("first"); err != nil || id != 1 {
		t.Fatal(id, err)
	}
	m.Search(t, schedtest.Options{})
}
