package setupglobal

import "github.com/loov/schedtest"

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
func Push(s *schedtest.Scenario) {
	s.Go("write", func(a *schedtest.Actor) {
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

func ReadsReceiver(s *schedtest.Scenario) {
	s.Go("read", func(*schedtest.Actor) { new(stamp[int]).read() })
}

func CapturesReceiver(s *schedtest.Scenario) {
	s.Go("read", func(*schedtest.Actor) { new(stamp[int]).closeOver() })
}

func ReusesReceiver(s *schedtest.Scenario) {
	s.Go("write", func(*schedtest.Actor) {
		p := new(stamp[int])
		q := p
		p.push(0)
		q.push(1)
	})
}

func StoredReceiver(s *schedtest.Scenario) {
	s.Go("write", func(*schedtest.Actor) {
		p := &stamp[int]{n: 2}
		p.push(0)
	})
}

func helperRead() { new(stamp[int]).read() }

func ReadsInHelper(s *schedtest.Scenario) {
	s.Go("read", func(*schedtest.Actor) { helperRead() })
}
