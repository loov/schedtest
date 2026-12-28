package maps

import st "github.com/loov/schedtest"

type alias = map[string]int

func Alias(s *st.Scenario) {
	m := alias{"b": 2, "a": 1}
	other := m
	s.Go("edit", func(a *st.Actor) {
		view := m
		k := "a"
		if a.Choose("pick", 2) != 0 {
			k = "b"
		}
		x, ok := view[k]
		a.Step("hold")
		if !ok || x != other[k] {
			panic("lost lookup")
		}
		delete(other, k)
		if _, ok := view[k]; ok || len(view) != 1 {
			panic("delete")
		}
		view[k] = x + 1
		m[k]++
		a.Step("replace")
		if other[k] != x+2 || len(other) != 2 {
			panic("alias")
		}
		clear(view)
		if len(m) != 0 || m[k] != 0 {
			panic("clear")
		}
	})
	s.Invariant(func() bool { return len(m) <= 2 })
}

func Merge(s *st.Scenario) {
	m := make(map[int]int)
	s.Go("first", func(a *st.Actor) { m[1] = 7 })
	s.Go("second", func(a *st.Actor) { m[2] = 9 })
	s.Go("observe", func(a *st.Actor) {
		if len(m) == 2 {
			if m[1]+m[2] != 16 {
				panic("missing")
			}
			clear(m)
		}
	})
}

func Group(s *st.Scenario) {
	m := map[int]string{}
	s.Group("fill", 3, func(a *st.Actor) {
		i := a.Index()
		m[i] = "value"
		a.Step("check")
		if m[i] != "value" {
			panic("wrong key")
		}
	})
}

func Rebound(s *st.Scenario) {
	m := map[int]int{}
	s.Go("replace", func(a *st.Actor) { m = map[int]int{1: 2}; delete(m, 1) })
}

func Unsupported(s *st.Scenario) {
	m := map[int][]int{}
	s.Go("write", func(a *st.Actor) { m[1] = []int{2} })
}

func NilWrite(s *st.Scenario) {
	var m map[int]int
	s.Go("write", func(a *st.Actor) { m[1] = 2 })
}

func CheckWrite(s *st.Scenario) {
	m := map[int]int{}
	s.Go("read", func(a *st.Actor) {
		if len(m) != 0 {
			panic("bad")
		}
	})
	s.Invariant(func() bool { m[1] = 1; return true })
}

// A range starts with the keys in the map at entry. Later edits can
// change values or remove keys while the iterator is suspended.
func Range(s *st.Scenario) {
	m := map[int]int{2: 2, 1: 1}
	s.Go("scan", func(a *st.Actor) {
		for k, v := range m {
			if k == 1 {
				a.Step("hold")
				switch a.Choose("edit", 3) {
				case 0:
					delete(m, 2)
				case 1:
					m[2] = 9
				case 2:
					clear(m)
					m[2] = 9
				}
				m[3] = 3
			} else if k != 2 || v != 9 {
				panic("stale iterator")
			}
		}
	})
}

func Repeated(s *st.Scenario) {
	m := map[int]int{}
	s.Go("grow", func(a *st.Actor) {
		for i := range 10 {
			m[i] = i
		}
	})
}

// Both workers allocate at the same instruction. After the pause
// the only use of the map is through the iterator.
func LocalRange(s *st.Scenario) {
	s.Group("scan", 2, func(a *st.Actor) {
		n := a.Index() + 1
		m := map[int]int{2: n, 1: 10}
		sum := 0
		for k, v := range m {
			sum += v
			if k == 1 {
				a.Step("next")
			}
		}
		if sum != 10+n {
			panic("lost map")
		}
	})
}

func LocalDead(s *st.Scenario) {
	s.Go("allocate", func(a *st.Actor) {
		m := map[bool]int{true: a.Choose("v", 2)}
		m[false] = m[true]
		if len(m) != 2 || m[false] != m[true] {
			panic("lookup")
		}
		a.Step("drop")
	})
}

func replace[K comparable](a *st.Actor, m map[K]int, key K) int {
	v, ok := m[key]
	a.Step("hold")
	if !ok {
		return 0
	}
	delete(m, key)
	m[key] = v + 2
	return v + len(m)
}

func Forward(s *st.Scenario) {
	m := map[string]int{"x": 3}
	s.Go("edit", func(a *st.Actor) {
		f := func(k string) int { return replace(a, m, k) }
		if f("x") != 4 || m["x"] != 5 {
			panic("shared")
		}
		local := map[int]int{1: 8}
		if replace(a, local, 1) != 9 || local[1] != 10 {
			panic("local")
		}
	})
}

func resetMap(m map[int]int) {
	m = map[int]int{}
	m[1] = 9
}

func Parameter(s *st.Scenario) {
	m := map[int]int{1: 7}
	s.Go("edit", func(a *st.Actor) {
		resetMap(m)
		if m[1] != 7 {
			panic("rebound parameter")
		}
	})
}

func Borrow(s *st.Scenario) {
	data := []int{1, 2}
	tail := data[1:]
	m := map[int]*int{1: &data[0], 2: &data[1]}
	s.Go("edit", func(a *st.Actor) {
		k := 1 + a.Choose("which", 2)
		p := m[k]
		delete(m, k)
		a.Step("hold")
		*p = 9
		if data[k-1] != 9 || tail[0] != data[1] || m[k] != nil {
			panic("stale pointer")
		}
	})
}

func Missing(s *st.Scenario) {
	data := []int{7}
	m := map[int]*int{1: &data[0]}
	s.Go("edit", func(a *st.Actor) {
		delete(m, 1)
		defer func() {
			if recover() == nil {
				panic("missing panic")
			}
		}()
		*m[1] = 99
	})
	s.Invariant(func() bool { return data[0] == 7 })
}

func MapEscape(s *st.Scenario) {
	data := []int{7}
	m := map[int]*int{1: &data[0]}
	s.Go("edit", func(a *st.Actor) { m[1] = new(int) })
}

func remove(m map[int]*int) int {
	delete(m, 1)
	return 9
}

func ChangedOperand(s *st.Scenario) {
	data := []int{1}
	m := map[int]*int{1: &data[0]}
	s.Go("write", func(a *st.Actor) {
		*m[1] = remove(m)
	})
}

func PausedOperand(s *st.Scenario) {
	data := []int{1}
	m := map[int]*int{1: &data[0]}
	s.Go("write", func(a *st.Actor) { *m[1] = a.Choose("value", 2) })
	s.Go("remove", func(a *st.Actor) { delete(m, 1) })
}

func putValue[K comparable](m map[K]int, k K, v int) {
	m[k] = v
}

// A store in a helper runs once per inner trip, for each worker.
// The private map only needs one worker's share of the keys.
func Nested(s *st.Scenario) {
	m := map[int]int{}
	alias := m
	s.Group("fill", 2, func(a *st.Actor) {
		local := map[int]int{}
		start := a.Index() * 6
		for i := range 2 {
			for j := 0; j < 3; j++ {
				k := start + i*3 + j
				putValue(alias, k, k+1)
				local[k] = k + 1
			}
		}
		a.Step("filled")
		if len(local) != 6 || local[start+5] != start+6 || m[start+5] != start+6 {
			panic("missing key")
		}
	})
}

func Growing(s *st.Scenario) {
	m := map[int]int{1: 2}
	s.Go("grow", func(a *st.Actor) {
		for k := range m {
			m[k+1] = k
		}
	})
}

func TooLarge(s *st.Scenario) {
	m := map[int]int{}
	s.Go("grow", func(a *st.Actor) {
		for i := range 64 {
			for j := range 64 {
				m[i*64+j] = i
			}
		}
	})
}

func UnknownSize(s *st.Scenario) {
	m := map[int]int{}
	s.Go("grow", func(a *st.Actor) {
		n := a.Choose("count", 3)
		for i := range n {
			m[i] = i
		}
	})
}

// Both calls use the same generic function body but each has its
// own iterator, saved key list and loop bound.
func total[K comparable](a *st.Actor, m map[K]int) int {
	n := 0
	for _, v := range m {
		a.Step("add")
		n += v
	}
	return n
}

func Totals(s *st.Scenario) {
	big := map[int]int{1: 1, 2: 2, 3: 3}
	s.Go("sum", func(a *st.Actor) {
		small := map[int]int{1: 8}
		if total(a, small) != 8 || total(a, big) != 6 || total(a, map[string]int{"x": 4, "y": 3}) != 7 {
			panic("sum")
		}
	})
}

func MissingRead(s *st.Scenario) {
	data := []int{7}
	m := map[int]*int{0: &data[0]}
	s.Go("read", func(a *st.Actor) {
		p := m[a.Choose("key", 2)]
		a.Step("dereference")
		if *p != 7 {
			panic("stale value")
		}
	})
}

func MissingWrite(s *st.Scenario) {
	data := []int{7}
	m := map[int]*int{0: &data[0]}
	s.Go("write", func(a *st.Actor) {
		p := m[a.Choose("key", 2)]
		a.Step("dereference")
		*p = 9
		if data[0] != 9 {
			panic("stale address")
		}
	})
}

// Both edit paths must merge with the untouched table at the pause.
// Inserting false shifts true to a slot that starts out empty.
func Erase(s *st.Scenario) {
	m := map[bool]string{true: "kept"}
	s.Go("edit", func(a *st.Actor) {
		switch a.Choose("path", 3) {
		case 1:
			m[false] = "removed"
			delete(m, false)
		case 2:
			delete(m, true)
			m[true] = "kept"
		}
		a.Step("joined")
		if len(m) != 1 || m[true] != "kept" {
			panic("shifted value")
		}
	})
}

// Both loops fill their exact extent. Charging the final test as an
// insertion in each loop would exceed the 1,024-slot limit.
func FullTable(s *st.Scenario) {
	m := map[int]int{}
	s.Go("fill", func(a *st.Actor) {
		for i := range 32 {
			for j := 0; j < 32; j++ {
				m[32*i+j] = i
			}
		}
		if len(m) != 1024 || m[1023] != 31 {
			panic("short table")
		}
	})
}

// The last failed test at the loop head still executes a store.
func FinalWrite(s *st.Scenario) {
	m := map[int]int{}
	s.Go("fill", func(a *st.Actor) {
		for i := -1; ; i++ {
			m[i] = i
			if i < 3 {
				continue
			}
			break
		}
		if len(m) != 5 || m[3] != 3 {
			panic("last trip")
		}
	})
}
