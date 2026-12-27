package dynamic

import st "github.com/loov/schedtest"

// Drive the same recursive function as exercise without the map or
// interface operations. Each return must run its own deferred closure.
func recursiveFrames(s *st.Scenario) {
	s.Go("actor", func(a *st.Actor) {
		depth := a.Choose("depth", 4)
		x, y := nested(a, depth)
		a.Step("returned")
		if x != 2 || y != depth+2 {
			panic("bad frame")
		}
	})
}

func adjust(a *st.Actor, n int) (x, y int) {
	defer func() { x = x * 2; y += x }()
	defer func() { x, y = y, x }()
	if n != 0 {
		a.Step("yes")
		return 3, 4
	}
	a.Step("no")
	return 5, 6
}

func returnOrder(s *st.Scenario) {
	s.Go("actor", func(a *st.Actor) {
		n := a.Choose("input", 2)
		x, y := adjust(a, n)
		if n == 0 {
			if x != 12 || y != 17 {
				panic("wrong zero")
			}
		} else if x != 8 || y != 11 {
			panic("wrong one")
		}
	})
}

func deferredWrite(a *st.Actor, p *int) (n int) {
	defer func() { *p = n }()
	a.Step("publish")
	return 1
}
func externalDefer(s *st.Scenario) {
	var n int
	s.Go("external", func(a *st.Actor) { deferredWrite(a, &n) })
}

func deferredPause(a *st.Actor) (n int) {
	defer func() { a.Step("deferred"); n++ }()
	return 1
}
func pausingDefer(s *st.Scenario) {
	s.Go("defer", func(a *st.Actor) { deferredPause(a) })
}

func conditionalResult(a *st.Actor) (n int) {
	if a.Choose("defer", 2) != 0 {
		defer func() { n++ }()
	}
	return 1
}
func conditionalDefer(s *st.Scenario) {
	s.Go("defer", func(a *st.Actor) { conditionalResult(a) })
}

// Channel delivery can resume the innermost frame directly or leave
// it waiting for a handoff. Each invocation has a separate result cell.
func receiveAt(a *st.Actor, depth int, in <-chan int) (x, y int) {
	defer func() { y++ }()
	if depth == 0 {
		v, ok := <-in
		if !ok {
			return -1, -1
		}
		return v, 0
	}
	return receiveAt(a, depth-1, in)
}

func deliver(out chan<- int, n int) {
	out <- n
}

func handoffFrames(s *st.Scenario) {
	in := make(chan int)
	s.Go("recv", func(a *st.Actor) {
		n := a.Choose("depth", 3)
		x, y := receiveAt(a, n, in)
		if x != 7 || y != n+1 {
			panic("wrong transfer")
		}
	})
	s.Go("send", func(*st.Actor) { deliver(in, 7) })
}

func closedFrames(s *st.Scenario) {
	in := make(chan int)
	s.Go("recv", func(a *st.Actor) {
		x, y := receiveAt(a, 2, in)
		if x != -1 || y != 2 {
			panic("missed close")
		}
	})
	s.Go("close", func(*st.Actor) { close(in) })
}

func dynamicChannel(s *st.Scenario) {
	left, right := make(chan int, 1), make(chan int, 1)
	s.Go("send", func(a *st.Actor) {
		target := left
		if a.Choose("channel", 2) == 1 {
			target = right
		}
		deliver(target, 1)
	})
}
