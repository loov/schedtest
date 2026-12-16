package modeltest

import (
	"testing"

	"github.com/loov/schedtest"
)

// TestMap checks that iteration, deletion and updates through aliases see the
// same map.
func TestMap(t *testing.T) {
	setup := func(s *schedtest.Scenario) {
		m := map[string]int{"b": 2, "a": 1}
		s.Go("", func(a *schedtest.Actor) {
			alias := m
			n := 0
			for k, x := range m {
				n = n*10 + x
				a.Step("range")
				delete(alias, k)
			}
			if n != 12 || len(m) != 0 {
				panic("range")
			}
			m["c"] = 3
			if x, ok := alias["c"]; !ok || x != 3 {
				panic("lost value")
			}
			clear(alias)
			if _, ok := m["c"]; ok {
				panic("clear")
			}
		})
	}
	m, err := (schedtest.ModelConfig{Mode: schedtest.ModelCompare}).Compile(setup)
	if err != nil {
		t.Fatal(err)
	}
	m.Search(t, schedtest.Options{})
}
