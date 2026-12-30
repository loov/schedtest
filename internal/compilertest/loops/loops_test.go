package loops

import st "github.com/loov/schedtest"

// Each actor runs 2,048 iterations between scheduling points. Compare
// arithmetic, a call or the addressing mode without changing the search.
func word(s *st.Scenario) {
	s.Go("word", func(a *st.Actor) {
		a.Step("loop")
		v := 0
		for i := 0; i < 2048; i++ {
			v = v*3 + 1
		}
		if v&255 != 0 {
			panic("word")
		}
	})
}

func narrow(s *st.Scenario) {
	s.Go("narrow", func(a *st.Actor) {
		a.Step("loop")
		v := uint8(0)
		for i := 0; i < 2048; i++ {
			v = v*3 + 1
		}
		if v != 0 {
			panic("narrow")
		}
	})
}

func next(v int) int { return v*3 + 1 }

func helper(s *st.Scenario) {
	s.Go("helper", func(a *st.Actor) {
		a.Step("loop")
		v := 0
		for i := 0; i < 2048; i++ {
			v = next(v)
		}
		if v&255 != 0 {
			panic("helper")
		}
	})
}

func pointer(s *st.Scenario) {
	x := &[8]int{1, 2, 3, 4, 5, 6, 7, 8}
	s.Go("pointer", func(a *st.Actor) {
		a.Step("loop")
		v := 0
		for i := 0; i < 2048; i++ {
			v += x[i&7]
		}
		if v != 9216 {
			panic("array")
		}
	})
}

func slice(s *st.Scenario) {
	x := []int{1, 2, 3, 4, 5, 6, 7, 8}
	s.Go("slice", func(a *st.Actor) {
		a.Step("loop")
		v := 0
		for i := 0; i < 2048; i++ {
			v += x[i&7]
		}
		if v != 9216 {
			panic("slice")
		}
	})
}

func nested(s *st.Scenario) {
	x := []int{1, 2, 3, 4, 5, 6, 7, 8}
	s.Go("nested", func(a *st.Actor) {
		a.Step("loop")
		v, p, q := 0, 1, 2
		for i := 0; i < 256; i++ {
			for j := range x {
				p, q = q, p
				v += p * x[j] % 7
			}
		}
		if v != 6144 {
			panic("nested")
		}
	})
}

// calibrate supplies a zero-trip path, a short loop and a fault in the
// same generated function. Keep the loop bound a runtime argument.
func calibrate(s *st.Scenario, n int) {
	x := []int{1, 2, 3}
	s.Go("loop", func(a *st.Actor) {
		defer func() {
			if (recover() != nil) != (n > 3) {
				panic("wrong recovery")
			}
		}()
		sum := 0
		for i := 0; i < n; i++ {
			sum += x[i]
		}
		if sum != n*(n+1)/2 {
			panic("sum")
		}
	})
}

func namedWords(s *st.Scenario) {
	type index uint8
	type flag bool
	var plus flag
	var last index = 255
	last++
	s.Go("named", func(a *st.Actor) {
		v := index(a.Choose("pick", 2))
		plus = flag(v != 0)
		a.Step("keep")
		if bool(plus) != (v != 0) || last != 0 || v-1 != index(int(v)-1) {
			panic("named words")
		}
	})
}

func integralConstants(s *st.Scenario) {
	integralSetup[int](s)
}

func integralSetup[T ~int](s *st.Scenario) {
	var data [3]int
	data[T(1.0)] = int(T(3 + 0i))
	s.Go("constants", func(a *st.Actor) {
		v := a.Choose("pick", int(T(2.0)))
		total := 0
		for i := T(0.0); i < T(3+0i); i++ {
			total += data[i]
		}
		if total != 3 || v<<(3+0i) != 8*v || data[T(1+0i)] != 3 {
			panic("integral constants")
		}
	})
}

func checkPastEnd(s *st.Scenario) {
	var a [2]int
	s.Go("set", func(*st.Actor) { a[0] = 1 })
	s.Invariant(func() bool {
		for i := 0; i < 3; i++ {
			if a[i] < 0 {
				return false
			}
		}
		return true
	})
}

func checkAfterLoop(s *st.Scenario) {
	var a [2]int
	s.Go("set", func(*st.Actor) { a[0] = 1 })
	s.Invariant(func() bool {
		i := 0
		for i < 2 {
			i++
		}
		return a[i] == 0
	})
}

func recursiveCheck(x *int) bool { return *x == 1 || recursiveCheck(x) }

func checkRecurse(s *st.Scenario) {
	var x int
	s.Go("set", func(*st.Actor) { x = 1 })
	s.Invariant(func() bool { return recursiveCheck(&x) })
}

func incrementCheck(x *int) bool { *x++; return true }

func checkWrite(s *st.Scenario) {
	var x int
	s.Go("set", func(*st.Actor) { x = 1 })
	s.Invariant(func() bool { return incrementCheck(&x) })
}

func zeroCheck(x *int) bool { return *x == 0 }

func checkDifferentCells(s *st.Scenario) {
	var x, y int
	s.Go("set", func(*st.Actor) { x = 1 })
	s.Invariant(func() bool { return zeroCheck(&x) && zeroCheck(&y) })
}
