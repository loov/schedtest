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
			if (n != 12 && n != 21) || len(m) != 0 {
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

// pair is a map key the model cannot store, which is fine in a nil map.
type pair struct{ a, b int }

// TestNilMapStructKey checks reads, deletes and range over a nil map whose
// key type the model does not support for stored entries.
func TestNilMapStructKey(t *testing.T) {
	schedtest.ModelConfig{}.Check(t, func(s *schedtest.Scenario) {
		var m map[pair]int
		s.Go("", func(*schedtest.Actor) {
			if _, ok := m[pair{1, 2}]; ok || m[pair{}] != 0 || len(m) != 0 {
				panic("lookup")
			}
			for range m {
				panic("range")
			}
			delete(m, pair{})
		})
	}, schedtest.Options{})
}

// pairKey is a composite map key.
type pairKey struct {
	name string
	id   uint8
	on   bool
}

// TestCompositeMapKeys checks struct and array keys, including zero keys,
// lookups, deletes and the sorted range order.
func TestCompositeMapKeys(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		m := map[pairKey]int{}
		grid := map[[2]int]string{}
		s.Go("", func(*schedtest.Actor) {
			m[pairKey{"b", 1, true}] = 1
			m[pairKey{"a", 200, false}] = 2
			m[pairKey{}] = 3
			m[pairKey{"b", 1, true}]++
			if len(m) != 3 || m[pairKey{"b", 1, true}] != 2 || m[pairKey{}] != 3 {
				panic("lookup")
			}
			if _, ok := m[pairKey{"b", 1, false}]; ok {
				panic("found a missing key")
			}
			var order []string
			for k := range m {
				order = append(order, k.name)
			}
			if len(order) != 3 || order[0] != "" || order[1] != "a" || order[2] != "b" {
				panic("order")
			}
			delete(m, pairKey{"a", 200, false})
			grid[[2]int{1, -1}] = "x"
			grid[[2]int{0, 5}] = "y"
			if len(m) != 2 || grid[[2]int{1, -1}] != "x" || grid[[2]int{0, 5}] != "y" || grid[[2]int{}] != "" {
				panic("array keys")
			}
		})
	}, schedtest.Options{})
}
