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
type pair struct {
	a int
	b *int
}

// TestNilMapStructKey checks reads, deletes and range over a nil map whose
// key type the model does not support for stored entries.
func TestNilMapStructKey(t *testing.T) {
	schedtest.ModelConfig{}.Check(t, func(s *schedtest.Scenario) {
		var m map[pair]int
		s.Go("", func(*schedtest.Actor) {
			if _, ok := m[pair{1, nil}]; ok || m[pair{}] != 0 || len(m) != 0 {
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

type mapNode struct{ id int }

// TestAddressMapKeys checks pointer and channel map keys across
// collections that move the keys.
func TestAddressMapKeys(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		s.Go("", func(a *schedtest.Actor) {
			ids := map[*mapNode]int{}
			var keep []*mapNode
			for i := range 6 {
				junk := &mapNode{-1}
				n := &mapNode{i}
				// The collector reaches keep before the map, so the
				// keys move in the reverse of their address order.
				keep = append([]*mapNode{n}, keep...)
				ids[n] = i
				_ = junk
				a.Step("add")
			}
			delete(ids, keep[5])
			keep[5] = nil
			a.Step("delete")
			visited := 0
			for n, id := range ids {
				a.Step("visit")
				if n.id != id {
					panic("pair")
				}
				delete(ids, keep[0])
				visited++
			}
			if visited != 4 && visited != 5 {
				panic("range")
			}
			for _, n := range keep[1:5] {
				if ids[n] != n.id {
					panic("lookup")
				}
			}
			ch1, ch2 := make(chan int), make(chan int)
			names := map[chan int]string{ch1: "a", ch2: "b"}
			a.Step("chan")
			if names[ch1] != "a" || names[ch2] != "b" || len(names) != 2 {
				panic("chan")
			}
		})
	}, schedtest.Options{})
}

func sumMapValues[K comparable](m map[K]int) int {
	sum := 0
	for _, v := range m {
		sum += v
	}
	return sum
}

func TestRangeBlankKey(t *testing.T) {
	schedtest.ModelConfig{Mode: schedtest.ModelCompare}.Check(t, func(s *schedtest.Scenario) {
		s.Go("", func(*schedtest.Actor) {
			if sumMapValues(map[int]int{13: 1, 17: 2}) != 3 || sumMapValues(map[int]int{1: 1, 2: 2}) != 3 ||
				sumMapValues(map[string]int{"x": 2, "y": 3}) != 5 {
				panic("range with blank key")
			}
		})
	}, schedtest.Options{})
}

func TestAddressMapOrder(t *testing.T) {
	schedtest.ModelConfig{Mode: schedtest.ModelCompare}.Check(t, func(s *schedtest.Scenario) {
		var refs [2]*int
		var chans [2]chan int
		s.Go("", func(a *schedtest.Actor) {
			x, y := new(int), new(int)
			ch1, ch2 := make(chan int), make(chan int)
			refs = [2]*int{y, x}
			chans = [2]chan int{ch2, ch1}
			m := map[*int]int{x: 1, y: 2}
			c := map[chan int]int{ch1: 1, ch2: 2}
			a.Step("relocate")
			for k, v := range m {
				if k != refs[1] || v != 1 {
					panic("pointer key order")
				}
				break
			}
			for k, v := range c {
				if k != chans[1] || v != 1 {
					panic("channel key order")
				}
				break
			}
		})
	}, schedtest.Options{})
}

func TestBlankFields(t *testing.T) {
	schedtest.ModelConfig{Mode: schedtest.ModelCompare}.Check(t, func(s *schedtest.Scenario) {
		s.Go("", func(*schedtest.Actor) {
			type key struct {
				_     int
				_     [2]struct{ N int }
				Value int
			}
			n := 0
			next := func() int { n++; return n }
			makeKey := func() key { return key{next(), [2]struct{ N int }{{next()}}, 2} }
			a, b := makeKey(), makeKey()
			if n != 4 || a != b || a != (key{Value: 2}) || a == (key{Value: 1}) {
				panic("blank fields")
			}
			if any(a) != any(b) {
				panic("boxed")
			}
			m := map[key]int{a: 3}
			if m[b] != 3 {
				panic("lookup")
			}
			m[b] = 4
			if len(m) != 1 || m[a] != 4 {
				panic("insert")
			}
			delete(m, a)
			if len(m) != 0 {
				panic("delete")
			}
		})
	}, schedtest.Options{})
}

func TestNilMapInterfaceKey(t *testing.T) {
	schedtest.Both(t, func(s *schedtest.Scenario) {
		s.Go("", func(a *schedtest.Actor) {
			type key struct{ A [2]any }
			var m map[any]int
			var n map[key]int
			bad := key{[2]any{1, []int{}}}
			for _, f := range []func(){
				func() { _ = m[[]int{}] },
				func() { _, _ = m[[]int{}] },
				func() { delete(m, []int{}) },
				func() { _ = m[bad] },
				func() { _ = n[bad] },
				func() { delete(n, bad) },
			} {
				panicProgram(a, "runtime hash of unhashable type: []int", f)
			}
			good := key{[2]any{nil, 1}}
			delete(n, good)
			if m[nil] != 0 || m[good] != 0 || n[good] != 0 {
				panic("nil map lookup")
			}
		})
	})
}

func TestDynamicMapKeys(t *testing.T) {
	schedtest.ModelConfig{Mode: schedtest.ModelCompare}.Check(t, func(s *schedtest.Scenario) {
		s.Go("keys", func(a *schedtest.Actor) {
			type alias = any
			type key struct{ P *int }
			m := make(map[alias]int)
			bad := []int{1}
			panicProgram(a, "runtime hash of unhashable type: []int", func() { delete(m, bad) })
			p := new(int)
			m[key{p}], m[nil], m[0] = 1, 2, 3
			z := float64(m[1])
			m[z] = 4
			m[-z] = 5
			panicProgram(a, "runtime runtime error: hash of unhashable type []int", func() { m[bad] = 1 })
			panicProgram(a, "runtime runtime error: hash of unhashable type []int", func() { _ = m[[2]any{z / z, bad}] })
			n := 0
			for k, x := range m {
				a.Step("relocate")
				if m[k] != x {
					panic("lost key")
				}
				n += x
			}
			if n != 11 || m[key{p}] != 1 || m[z] != 5 || len(m) != 4 {
				panic("wrong map")
			}
			delete(m, key{p})
			if len(m) != 3 {
				panic("delete")
			}
		})
	}, schedtest.Options{})
}

func nanKeys[K comparable](a *schedtest.Actor, nan K) {
	m := map[K]int{nan: 1}
	m[nan] = 2
	delete(m, nan)
	if m[nan] != 0 || len(m) != 2 {
		panic("found NaN")
	}
	n := 0
	for k, x := range m {
		a.Step("next")
		if k == k {
			panic("not NaN")
		}
		n += x
		m[nan] = 4
	}
	if n != 3 {
		panic("lost duplicate NaN")
	}
	n = 0
	for range m {
		clear(m)
		m[nan] = 5
		a.Step("clear")
		n++
	}
	if n != 1 {
		panic("stale NaN")
	}
}

func TestNaNMapKeys(t *testing.T) {
	schedtest.ModelConfig{Mode: schedtest.ModelCompare}.Check(t, func(s *schedtest.Scenario) {
		s.Go("nan", func(a *schedtest.Actor) {
			var zero float64
			nanKeys(a, zero/zero)
			nanKeys[any](a, zero/zero)
			nanKeys(a, complex(zero/zero, zero))
		})
	}, schedtest.Options{})
}

// TestRangeKeys checks the deterministic subset of Go map iteration that
// the model explores. The key list is fixed, each value is read on demand.
func TestRangeKeys(t *testing.T) {
	schedtest.ModelConfig{Mode: schedtest.ModelCompare}.Check(t, func(s *schedtest.Scenario) {
		s.Go("range", func(a *schedtest.Actor) {
			mode := a.Choose("edit", 4)
			m := map[int]int{1: 1, 2: 2}
			alias := m
			sum := 0
			for k, v := range m {
				sum += v
				if k == 1 {
					switch mode {
					case 0, 1:
						delete(alias, 2)
					case 2:
						clear(alias)
					}
					if mode != 0 {
						alias[2] = 9
					}
					alias[3] = 100
					a.Step("edited")
				}
			}
			if mode == 0 && sum != 1 || mode != 0 && sum != 10 {
				a.Fatal("unexpected range sum", sum)
			}
		})
	}, schedtest.Options{})
}
