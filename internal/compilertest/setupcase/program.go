package setupcase

import "github.com/loov/schedtest"

// Every trip through the first loop allocates a new i. Both actors
// from the second loop share the final value of j.
func Bindings(s *schedtest.Scenario) {
	for i := 0; i < 2; i++ {
		s.Go("local", func(a *schedtest.Actor) {
			if i != a.Index() {
				a.Fatal("wrong iteration")
			}
		})
	}
	var j int
	for j = 0; j < 2; j++ {
		s.Go("", func(a *schedtest.Actor) {
			if j != 2 {
				a.Fatal("unshared loop variable")
			}
		})
	}
}

type cell[T any] struct{ value T }

// Skip an iteration, choose a registration name and count, and bind
// one struct per registration, shared by every member of that group.
func Branches(s *schedtest.Scenario) {
	for i := range 3 {
		if i == 1 {
			continue
		}
		name, n := "first", 1
		if i > 0 {
			name, n = "pair", 2
		}
		var box cell[int]
		box.value = i
		s.Group(name, n, func(a *schedtest.Actor) {
			before := box.value
			a.Step("pause")
			if a.Index() == 0 && before != 0 || a.Index() > 0 && before < 2 {
				a.Fatal("wrong group")
			}
			box.value = before + 1
		})
		s.Invariant(func() bool { return box.value >= i && box.value <= i+n })
	}
}

func Views(s *schedtest.Scenario) {
	var data [4]int
	tail := data[1:3:4]
	for i := range tail {
		tail[i] = i + 1
	}
	for j := 0; j < cap(tail); j++ {
		data[j+1] += data[j]
	}
	for i := range len(tail) {
		if data[i+1] != tail[i] {
			panic("wrong alias")
		}
		s.Go("write", func(a *schedtest.Actor) {
			v := tail[i]
			if i != a.Index() || v != 2*i+1 {
				a.Fatal("wrong element")
			}
			tail[i] = v + 1
		})
	}
	s.Invariant(func() bool { return data[0] == 0 && data[3] == 3 })
}

// The incoming operands of the two loop phis must swap in parallel.
func Rotate(s *schedtest.Scenario) {
	a, b := 1, 2
	for range 3 {
		a, b = b, a
	}
	var saved int
	if a > b {
		saved = a*10 + b
	} else {
		panic("lost swap")
	}
	s.Go("rotate", func(x *schedtest.Actor) {
		if saved != 21 {
			x.Fatal("wrong rotation")
		}
	})
}

func Width(s *schedtest.Scenario) {
	n := 257
	u := uint8(255)
	k := int8(-128)
	v := uint64(1 << 63)
	z := ^uint(0)
	if uint8(n) != 1 || u+1 != 0 || k/-1 != -128 || v+v != 0 || int(z) != -1 || ^u != 0 {
		panic("wrong width")
	}
	s.Go("live", func(*schedtest.Actor) {})
}

func Nested(s *schedtest.Scenario) {
	var v int
	for i := range 4 {
		for j := range 3 {
			if i == 2 {
				break
			}
			v += i + j
		}
	}
	if v == 21 {
		s.Go("nested", func(*schedtest.Actor) { v++ })
		return
	}
	panic("wrong sum")
}

func Endless(s *schedtest.Scenario) {
	for {
	}
}
func OverBudget(s *schedtest.Scenario) {
	for range 100000 {
		s.Go("many", func(*schedtest.Actor) {})
	}
}
func BadGroup(s *schedtest.Scenario) {
	for i := range 2 {
		s.Group("bad", 1-i, func(*schedtest.Actor) {})
	}
}
func Divide(s *schedtest.Scenario) {
	for i := range 2 {
		s.Group("bad", 1/(1-i), func(*schedtest.Actor) {})
	}
}
func Bounds(s *schedtest.Scenario) {
	var a [1]int
	for i := range 2 {
		a[i] = i
	}
	s.Go("bad", func(*schedtest.Actor) { a[0]++ })
}
func Taken(s *schedtest.Scenario) {
	for i := range 2 {
		if i == 1 {
			panic("setup")
		}
		s.Go("first", func(*schedtest.Actor) {})
	}
}

var disabled bool
var enabled = true
var byInit bool

func init()   { enable() }
func enable() { byInit = true }

func ZeroGlobal(s *schedtest.Scenario) {
	if disabled {
		s.Go("optional", func(*schedtest.Actor) {})
	}
	s.Go("fixed", func(*schedtest.Actor) {})
}

func TrueGlobal(s *schedtest.Scenario) {
	if enabled {
		s.Go("optional", func(*schedtest.Actor) {})
	}
	s.Go("fixed", func(*schedtest.Actor) {})
}

func Unknown(s *schedtest.Scenario) {
	if byInit {
		s.Go("unknown", func(*schedtest.Actor) {})
	}
	s.Go("fixed", func(*schedtest.Actor) {})
}

func Symmetric(s *schedtest.Scenario) {
	slots := make([]int, 2)
	for i := range slots {
		s.Go("worker", func(*schedtest.Actor) { slots[i]++ })
	}
	s.Lanes(0, slots)
}

// Neither a channel nor the captured index belongs to the allocation
// in the previous iteration, even though the actor code is identical.
func Channels(s *schedtest.Scenario) {
	for i := range 2 {
		ch := make(chan int, 1)
		s.Go("local", func(a *schedtest.Actor) {
			ch <- i
			a.Step("receive")
			if <-ch != a.Index() {
				a.Fatal("wrong channel")
			}
		})
	}
}

func Large(s *schedtest.Scenario) {
	for range 40 {
		var data [65536]int
		s.Go("large", func(a *schedtest.Actor) { data[0]++ })
	}
}

// These actors differ only in which view they capture.
func DistinctViews(s *schedtest.Scenario) {
	var data [2]int
	data[1] = 1
	for i := range 2 {
		local := data[i : i+1]
		s.Go("local", func(a *schedtest.Actor) {
			if local[0] != a.Index() {
				a.Fatal("wrong view")
			}
		})
	}
}

// Two captures of the same Go type can denote different records.
func DistinctRecords(s *schedtest.Scenario) {
	for i := range 2 {
		var item cell[int]
		item.value = i
		s.Go("item", func(a *schedtest.Actor) {
			if item.value != a.Index() {
				a.Fatal("wrong record")
			}
		})
	}
}
