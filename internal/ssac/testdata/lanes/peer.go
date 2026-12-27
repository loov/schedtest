package lanes

import st "github.com/loov/schedtest"

// Both columns use the same callback. The result still depends on
// which slice the caller passed before the pause.
func PeerColumns(s *st.Scenario) { register(s, peer[worker]) }

func peer[T ~int](i T, slots []int) int {
	return slots[(i+1)%2] + 1
}

// The first worker to run sees one and keeps two choices even if the
// peer clears its slot while that worker is paused.
func PeerOffset(s *st.Scenario) {
	s.Go("first", func(*st.Actor) {})
	slots := []int{1, 1}
	for i := range worker(2) {
		s.Go("worker", func(a *st.Actor) {
			slots[i] = 0
			n := slots[1-i]
			a.Step("pause")
			a.Choose("seen", n+1)
		})
	}
	st.Lanes(s, 1, slots)
}

func PeerPointer(s *st.Scenario) {
	register(s, func(i worker, slots []int) int {
		p := &i
		return slots[*p^1] + 1
	})
}

func PeerWrite(s *st.Scenario) {
	register(s, func(i worker, slots []int) int {
		slots[1-i] = 7
		return slots[i]
	})
}

func PeerAddress(s *st.Scenario) {
	register(s, func(i worker, slots []int) int {
		p := &slots[1-i]
		return read(p)
	})
}

func PeerLeak(s *st.Scenario) {
	register(s, func(i worker, slots []int) int {
		next := (i + 1) % 2
		return slots[next] + int(next)
	})
}

func PeerFour(s *st.Scenario) {
	collect(s, func(i worker, slots []int) int {
		return slots[(i+1)%2]
	})
}
