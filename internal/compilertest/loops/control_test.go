package loops

import (
	"testing"

	"github.com/loov/schedtest"
)

// The next iteration needs pick even though nothing uses it between
// the pause and the back edge. Its final use precedes the last pause.
func branch(s *schedtest.Scenario) {
	s.Go("branch", func(a *schedtest.Actor) {
		pick := a.Choose("pick", 3)
		x, y := 1, 2
		for i := 0; i < 3; i++ {
			if pick == i {
				a.Step("hit")
			} else {
				a.Step("miss")
			}
			x, y = y, x
		}
		if x != 2 || y != 1 {
			panic("swap")
		}
	})
}

// Resuming a pause can reach the shared update through a back edge.
// A reduction needs to see that access on both iterations.
func updates(s *schedtest.Scenario) {
	var n int
	s.Group("add", 2, func(a *schedtest.Actor) {
		for range 2 {
			n++
			a.Step("again")
		}
	})
	s.Go("clear", func(a *schedtest.Actor) { n = 0 })
}

func TestUpdatesShared(t *testing.T) {
	m, err := (schedtest.ModelConfig{SharedMemory: true}).Compile(updates)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range []schedtest.Reduction{schedtest.ReductionNone, schedtest.ReductionEntry, schedtest.ReductionPartialOrder, schedtest.ReductionDynamicOrder, schedtest.ReductionDPOR} {
		got, err := m.Explore(schedtest.Options{Reduction: r, Verify: r != schedtest.ReductionNone})
		if err != nil || !got.Complete {
			t.Fatal(r, got, err)
		}
	}
}

func unlimited(s *schedtest.Scenario) {
	s.Go("loop", func(a *schedtest.Actor) {
		for {
			a.Step("forever")
		}
	})
}
func descending(s *schedtest.Scenario) {
	s.Go("loop", func(a *schedtest.Actor) {
		for i := 0; i < 3; i-- {
			a.Step("again")
		}
	})
}
func overBudget(s *schedtest.Scenario) {
	s.Go("loop", func(a *schedtest.Actor) {
		for range 2048 {
			for range 2048 {
				a.Step("again")
			}
		}
	})
}
func skipIncrement(s *schedtest.Scenario) {
	s.Go("loop", func(a *schedtest.Actor) {
		for i := 0; i < 2; {
			if a.Step("again") {
				continue
			}
			i++
		}
	})
}
func skipTest(s *schedtest.Scenario) {
	s.Go("loop", func(a *schedtest.Actor) {
		for i := 0; i < 2 || a.Step("again"); i++ {
		}
	})
}
func changing(s *schedtest.Scenario) {
	data := []int{1, 2}
	s.Go("loop", func(a *schedtest.Actor) {
		for range data {
			a.Step("again")
		}
	})
	s.Go("resize", func(*schedtest.Actor) { data = data[:1] })
}
func allocating(s *schedtest.Scenario) {
	s.Go("loop", func(a *schedtest.Actor) {
		for i := 0; i < 2; i++ {
			data := []int{i}
			a.Step("again")
			if data[0] != i {
				panic("data")
			}
		}
	})
}
func wrapping(s *schedtest.Scenario) {
	s.Go("loop", func(a *schedtest.Actor) {
		for i := uint8(0); i <= 255; i++ {
			a.Step("again")
		}
	})
}

func growingText(s *schedtest.Scenario) {
	s.Go("loop", func(a *schedtest.Actor) {
		text := "a"
		for range 50 {
			text += text
		}
		if text == "" {
			panic("empty")
		}
	})
}

func mix[T int8 | uint64](v, delta T) T {
	x := v + delta
	return (x * x) ^ x
}

func odd(v uint64) bool { return v&1 != 0 }
func fold(v int8) int8  { return -v ^ int8(uint8(v)+1) }

// Both specializations are reachable from the same actor. Preserve
// the narrow intermediate as well as the result over the pause.
func arithmetic(s *schedtest.Scenario) {
	var n uint64
	s.Go("calculate", func(a *schedtest.Actor) {
		x, y := int8(126), uint64(1<<63)
		for range 2 {
			x = mix(x, int8(5))
			y = mix(y, uint64(3))
			a.Step("keep")
			x = fold(x)
		}
		if x != -3 || y != 9223372036854775972 || odd(y) {
			panic("result")
		}
		n = y
	})
	s.Invariant(func() bool { return !odd(n) })
}

func quotient(x, y int) int { return x / y }
func division(s *schedtest.Scenario) {
	s.Go("divide", func(a *schedtest.Actor) { _ = quotient(2, a.Choose("d", 2)) })
}
func increment(p *int) int { *p++; return *p }
func writeHelper(s *schedtest.Scenario) {
	var n int
	s.Go("write", func(a *schedtest.Actor) { _ = increment(&n) })
}
func capturedHelper(s *schedtest.Scenario) {
	s.Go("choose", func(a *schedtest.Actor) {
		k := a.Choose("factor", 2)
		f := func(x int) int { return x * k }
		_ = f(3)
	})
}
func helperBudget(s *schedtest.Scenario) {
	s.Go("loop", func(a *schedtest.Actor) {
		v := 1
		for range 30000 {
			v = next(next(next(next(next(next(next(next(v))))))))
		}
		if v == 1 {
			panic("unchanged")
		}
	})
}

// These operands were variables in Go, even where SSA propagated a
// constant across an assignment. The operations must wrap at runtime.
func truncate[T int8 | uint8]() T {
	wide := 511
	return T(wide)
}
func complement() uint8 {
	v := uint8(1)
	return ^v
}
func signedSum() int8 {
	a, b := int8(127), int8(1)
	return a + b
}
func wraps(s *schedtest.Scenario) {
	var ok bool
	s.Go("wrap", func(a *schedtest.Actor) {
		n := 257
		u := uint8(0)
		left, right := uint8(250), uint8(10)
		x := truncate[int8]()
		a.Step("check")
		ok = uint8(n) == 1 && ^u == 255 && left+right == 4 && x == -1 && truncate[uint8]() == 255 && complement() == 254 && signedSum() == -128
		if !ok {
			panic("wrap")
		}
	})
	s.Invariant(func() bool {
		i := 128
		return !ok || int8(i) == -128
	})
}

// The Go compiler evaluates the call before reading n in the sum.
// An explicit earlier assignment must still read the old value.
func operandOrder(s *schedtest.Scenario) {
	n := 4
	s.Go("sum", func(a *schedtest.Actor) {
		saved := n
		sum := n + increment(&n)
		a.Step("check")
		if saved != 4 || sum != 10 {
			panic("stale operand")
		}
	})
}

func capturedGroup(s *schedtest.Scenario) {
	s.Group("pair", 2, func(a *schedtest.Actor) {
		n := a.Index()
		step := func() {
			n++
			a.Step("add")
			if n != a.Index()+1 {
				panic("shared local")
			}
		}
		step()
	})
}
