package structcase

import st "github.com/loov/schedtest"

type transform interface{ apply(*st.Actor, int) int }
type addValue[T ~int] struct{ n T }
type doubleValue struct{}

func (d addValue[T]) apply(a *st.Actor, n int) int {
	a.Step("add")
	return n + int(d.n)
}
func (doubleValue) apply(a *st.Actor, n int) int {
	a.Step("double")
	return 2 * n
}

// The argument must run once before dispatch. The receiver is a value
// copy even when the local changes before the suspended call resumes.
func InterfaceCall(s *st.Scenario) {
	s.Go("worker", func(a *st.Actor) {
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

func DirectInterface(s *st.Scenario) {
	s.Go("worker", func(a *st.Actor) {
		n := a.Choose("n", 2)
		var fn transform = addValue[int]{n}
		if fn.apply(a, 1) != n+1 {
			panic("bad sum")
		}
	})
}

func NilInterface(s *st.Scenario) {
	s.Go("worker", func(a *st.Actor) {
		var fn transform
		if a.Choose("n", 2) == 1 {
			fn = doubleValue{}
		}
		fn.apply(a, 1)
	})
}

func PointerInterface(s *st.Scenario) {
	s.Go("worker", func(a *st.Actor) {
		var d *doubleValue
		var fn transform = d
		fn.apply(a, 1)
	})
}

func ReadInterface(s *st.Scenario) {
	s.Go("worker", func(a *st.Actor) {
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

func BranchReceiver(s *st.Scenario) {
	s.Go("worker", func(a *st.Actor) {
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

func BranchCopies(s *st.Scenario) {
	s.Go("worker", func(a *st.Actor) {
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

func ThreeReceivers(s *st.Scenario) {
	s.Go("worker", func(a *st.Actor) {
		var fn transform
		switch a.Choose("n", 3) {
		case 0:
			fn = addValue[int]{3}
		case 1:
			fn = addValue[int]{5}
		default:
			fn = doubleValue{}
		}
		fn.apply(a, 1)
	})
}

func CapturedReceiver(s *st.Scenario) {
	s.Go("worker", func(a *st.Actor) {
		var fn transform = doubleValue{}
		f := func() { fn.apply(a, 1) }
		f()
	})
}

func LoopReceiver(s *st.Scenario) {
	s.Go("worker", func(a *st.Actor) {
		var fn transform = doubleValue{}
		for range 2 {
			fn.apply(a, 1)
			fn = addValue[int]{1}
		}
	})
}
