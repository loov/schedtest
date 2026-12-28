package modeltest

import (
	"testing"

	"github.com/loov/schedtest"
)

func indexSum[T any](p *[3]T) int {
	sum := 0
	for i, _ := range *p {
		sum += i
	}
	return sum
}

func arrayRanges() {
	type row = [3]int
	var p *row
	n := 0
	func() {
		for range *p {
			n++
		}
	}()
	if n != 3 {
		panic("wrong index count")
	}

	// Indexing and conversions can panic, but neither makes len nonconstant.
	var rows []row
	for range rows[n] {
		n++
	}
	for range row(*p) {
		n++
	}
	if n != 9 {
		panic("wrong array length")
	}

	// A nonblank value, a function call or a receive requires evaluation.
	mustPanic := func(f func()) {
		defer func() {
			if recover() == nil {
				panic("missing dereference")
			}
		}()
		f()
	}
	mustPanic(func() {
		for _, x := range *p {
			_ = x
		}
	})
	get := func() *row { return p }
	mustPanic(func() {
		for range *get() {
		}
	})
	c := make(chan *row, 1)
	c <- p
	mustPanic(func() {
		for range *<-c {
		}
	})
}

func TestArrayRanges(t *testing.T) {
	arrayRanges()
	schedtest.ModelConfig{Interpret: useInterpreter}.Check(t, func(s *schedtest.Scenario) {
		s.Go("range", func(*schedtest.Actor) {
			arrayRanges()
			// Before Go 1.28 the compiler mishandles a trailing blank (issue 81697).
			if indexSum[int](nil) != 3 {
				panic("blank value changed the range")
			}
		})
	}, schedtest.Options{})
}
