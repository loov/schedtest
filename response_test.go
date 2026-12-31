package schedtest

import (
	"errors"
	"strings"
	"testing"

	"github.com/loov/schedtest/internal/search"
)

func TestRepeatedResponse(t *testing.T) {
	m, err := Compile(func(s *Scenario) {
		var n int
		s.LeadsTo("first", func() bool { return n == 1 }, func() bool { return n == 2 })
		s.LeadsTo("every close", func() bool { return n%2 == 1 }, func() bool { return n == 2 })
		s.Go("close", func(a *Actor) { n = 1; a.Step("begin"); n = 2; a.Step("return"); n = 3 })
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(Options{})
	var f *Failure
	if !errors.As(err, &f) || !strings.Contains(err.Error(), "every close") {
		t.Fatal(err)
	}
	_, err = m.Explore(Options{Schedule: search.Schedule(f.Path)})
	if err == nil || !strings.Contains(err.Error(), "every close") {
		t.Fatal(err)
	}
}
