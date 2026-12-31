package structcase

import "github.com/loov/schedtest"

type transform interface {
	apply(*schedtest.Actor, int) int
}
type addValue[T ~int] struct{ n T }
type doubleValue struct{}

func (d addValue[T]) apply(a *schedtest.Actor, n int) int {
	a.Step("add")
	return n + int(d.n)
}
func (doubleValue) apply(a *schedtest.Actor, n int) int {
	a.Step("double")
	return 2 * n
}

// The argument must run once before dispatch. The receiver is a value
// copy even when the local changes before the suspended call resumes.
func InterfaceCall(s *schedtest.Scenario) {
	s.Go("worker", func(a *schedtest.Actor) {
		n := a.Choose("receiver", 2)
		type alias = addValue[int]
		d := alias{3}
		var fn transform = d
		d.n = 9
		if n != 0 {
			fn = doubleValue{}
		}
		a.Step("selected")
		v := fn.apply(a, 2+a.Choose("argument", 2))
		if n == 0 && v != 5 && v != 6 || n == 1 && v != 4 && v != 6 {
			panic("wrong value")
		}
	})
}

func DirectInterface(s *schedtest.Scenario) {
	s.Go("worker", func(a *schedtest.Actor) {
		n := a.Choose("n", 2)
		var fn transform = addValue[int]{n}
		if fn.apply(a, 1) != n+1 {
			panic("bad sum")
		}
	})
}

func NilInterface(s *schedtest.Scenario) {
	s.Go("worker", func(a *schedtest.Actor) {
		var fn transform
		if a.Choose("n", 2) == 1 {
			fn = doubleValue{}
		}
		fn.apply(a, 1)
	})
}

func PointerInterface(s *schedtest.Scenario) {
	s.Go("worker", func(a *schedtest.Actor) {
		var d *doubleValue
		var fn transform = d
		fn.apply(a, 1)
	})
}

func ReadInterface(s *schedtest.Scenario) {
	s.Go("worker", func(a *schedtest.Actor) {
		var fn transform = doubleValue{}
		if a.Choose("n", 2) == 1 {
			fn = addValue[int]{3}
		}
		fn.apply(a, 1)
		if _, ok := fn.(doubleValue); ok {
			a.Step("other")
		}
	})
}

func BranchReceiver(s *schedtest.Scenario) {
	s.Go("worker", func(a *schedtest.Actor) {
		var fn transform = doubleValue{}
		want := 2
		if a.Choose("n", 2) != 0 {
			v := a.Choose("field", 2) + 4
			fn = addValue[int]{v}
			want = v + 1
		}
		a.Step("selected")
		if fn.apply(a, 1) != want {
			panic("lost field")
		}
	})
}

func BranchCopies(s *schedtest.Scenario) {
	s.Go("worker", func(a *schedtest.Actor) {
		var fn transform
		var want int
		if a.Choose("n", 2) == 0 {
			v := 3 + a.Choose("left", 2)
			fn = addValue[int]{v}
			want = v + 1
		} else {
			v := 7 + a.Choose("right", 2)
			fn = addValue[int]{v}
			want = v + 1
		}
		a.Step("selected")
		if fn.apply(a, 1) != want {
			panic("wrong copy")
		}
	})
}

func ThreeReceivers(s *schedtest.Scenario) {
	s.Go("worker", func(a *schedtest.Actor) {
		var fn transform
		n := a.Choose("n", 3)
		switch n {
		case 0:
			fn = addValue[int]{3}
		case 1:
			fn = addValue[int]{5}
		default:
			fn = doubleValue{}
		}
		a.Step("selected")
		v := fn.apply(a, 1)
		if n == 0 && v != 4 || n == 1 && v != 6 || n == 2 && v != 2 {
			panic("wrong receiver")
		}
	})
}

func FiveReceivers(s *schedtest.Scenario) {
	s.Go("worker", func(a *schedtest.Actor) {
		type alias = addValue[int]
		n := a.Choose("receiver", 5)
		var fn transform
		switch n {
		case 0:
			fn = alias{7}
		case 1:
			fn = alias{n + 7}
		case 2:
			fn = alias{9}
		case 3:
			fn = alias{10}
		default:
			fn = alias{n + 7}
		}
		arg := a.Choose("arg", 2)
		if fn.apply(a, arg) != n+7+arg {
			panic("wrong field")
		}
	})
}

func callChosen(f func(*schedtest.Actor), a *schedtest.Actor) {
	a.Step("before")
	f(a)
}

func ThreeCallbacks(s *schedtest.Scenario) {
	s.Go("worker", func(a *schedtest.Actor) {
		var f func(*schedtest.Actor)
		var seen int
		n := a.Choose("n", 3)
		switch n {
		case 0:
			f = func(a *schedtest.Actor) { a.Step("zero"); seen = 1 }
		case 1:
			f = func(a *schedtest.Actor) { a.Step("one"); seen = 2 }
		default:
			f = func(a *schedtest.Actor) { a.Step("two"); seen = 3 }
		}
		callChosen(f, a)
		if seen != n+1 {
			panic("wrong callback")
		}
	})
}

func PartialSwitch(s *schedtest.Scenario) {
	s.Go("worker", func(a *schedtest.Actor) {
		var fn transform
		switch a.Choose("n", 3) {
		case 0:
			fn = doubleValue{}
		case 1:
			fn = addValue[int]{5}
		}
		fn.apply(a, 1)
	})
}

func PointerSwitch(s *schedtest.Scenario) {
	s.Go("worker", func(a *schedtest.Actor) {
		var fn transform
		switch a.Choose("n", 3) {
		case 0:
			fn = doubleValue{}
		case 1:
			fn = addValue[int]{5}
		default:
			fn = (*doubleValue)(nil)
		}
		fn.apply(a, 1)
	})
}

func CapturedReceiver(s *schedtest.Scenario) {
	s.Go("worker", func(a *schedtest.Actor) {
		var fn transform = doubleValue{}
		f := func() { fn.apply(a, 1) }
		f()
	})
}

func LoopReceiver(s *schedtest.Scenario) {
	s.Go("worker", func(a *schedtest.Actor) {
		var fn transform = doubleValue{}
		for range 2 {
			fn.apply(a, 1)
			fn = addValue[int]{1}
		}
	})
}

func callTransform(f transform, a *schedtest.Actor, arg int) int {
	a.Step("calling")
	return f.apply(a, arg)
}

func forwardTransform[T ~int](a *schedtest.Actor, arg T, f transform) int {
	return callTransform(f, a, int(arg))
}

func ForwardReceiver(s *schedtest.Scenario) {
	s.Go("worker", func(a *schedtest.Actor) {
		type alias = transform
		n := a.Choose("receiver", 2)
		var fn alias = doubleValue{}
		if n == 1 {
			fn = addValue[int]{5}
		}
		arg := a.Choose("argument", 2)
		v := forwardTransform(a, arg, fn)
		if n == 0 && v != 2*arg || n == 1 && v != 5+arg {
			panic("wrong forwarded receiver")
		}
	})
}

func DirectForward(s *schedtest.Scenario) {
	s.Go("worker", func(a *schedtest.Actor) {
		n := a.Choose("field", 2)
		if callTransform(addValue[int]{n}, a, 3) != n+3 {
			panic("wrong field")
		}
	})
}

func ClosureForward(s *schedtest.Scenario) {
	s.Go("worker", func(a *schedtest.Actor) {
		f := func(t transform) int { return t.apply(a, 2) }
		n := a.Choose("field", 2)
		if f(addValue[int]{n}) != n+2 {
			panic("wrong closure argument")
		}
	})
}

func localTransform[T ~int](a *schedtest.Actor, n T) int {
	var fn transform = addValue[T]{n}
	return callTransform(fn, a, 1)
}

func HelperReceiver(s *schedtest.Scenario) {
	s.Go("worker", func(a *schedtest.Actor) {
		n := a.Choose("field", 2)
		first := localTransform(a, n)
		second := localTransform(a, n+2)
		if first != n+1 || second != n+3 {
			panic("mixed receivers")
		}
	})
}

func maybeCall(f transform, a *schedtest.Actor) int {
	if f == nil {
		return 0
	}
	return f.apply(a, 2)
}

func ReadForward(s *schedtest.Scenario) {
	s.Go("worker", func(a *schedtest.Actor) {
		maybeCall(doubleValue{}, a)
	})
}

func PointerForward(s *schedtest.Scenario) {
	s.Go("worker", func(a *schedtest.Actor) {
		callTransform((*doubleValue)(nil), a, 3)
	})
}

func LoopForward(s *schedtest.Scenario) {
	s.Go("worker", func(a *schedtest.Actor) {
		var fn transform = doubleValue{}
		for range 2 {
			callTransform(fn, a, 1)
			fn = addValue[int]{3}
		}
	})
}
