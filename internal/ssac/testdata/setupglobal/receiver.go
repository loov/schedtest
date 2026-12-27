package setupglobal

import st "github.com/loov/schedtest"

type stamp[T ~int] struct{ n T }

var marks int

func mark() int {
	marks = 10*marks + 1
	return marks
}

func (*stamp[T]) push(_ int) { marks = 10*marks + 2 }

func pushOnce() { new(stamp[int]).push(mark()) }

// The receiver and the parameter are unused, but evaluating the
// argument must still run once, before the method body.
func Push(s *st.Scenario) {
	s.Go("write", func(a *st.Actor) {
		for range 2 {
			new(stamp[int]).push(mark())
			a.Step("between")
		}
		pushOnce()
		if marks != 121212 {
			panic("wrong order")
		}
	})
}

func (p *stamp[T]) read() { marks = int(p.n) }

func (p *stamp[T]) closeOver() {
	f := func() { marks = int(p.n) }
	f()
}

func ReadsReceiver(s *st.Scenario) {
	s.Go("read", func(*st.Actor) { new(stamp[int]).read() })
}

func CapturesReceiver(s *st.Scenario) {
	s.Go("read", func(*st.Actor) { new(stamp[int]).closeOver() })
}

func ReusesReceiver(s *st.Scenario) {
	s.Go("write", func(*st.Actor) {
		p := new(stamp[int])
		q := p
		p.push(0)
		q.push(1)
	})
}

func StoredReceiver(s *st.Scenario) {
	s.Go("write", func(*st.Actor) {
		p := &stamp[int]{n: 2}
		p.push(0)
	})
}

func helperRead() { new(stamp[int]).read() }

func ReadsInHelper(s *st.Scenario) {
	s.Go("read", func(*st.Actor) { helperRead() })
}
