package lanes

import "github.com/loov/schedtest"

// Both columns use the same callback. The result still depends on
// which slice the caller passed before the pause.
func PeerColumns(s *schedtest.Scenario) { register(s, peer[worker]) }

func peer[T ~int](i T, slots []int) int {
	return slots[(i+1)%2] + 1
}

// The first worker to run sees one and keeps two choices even if the
// peer clears its slot while that worker is paused.
func PeerOffset(s *schedtest.Scenario) {
	s.Go("first", func(*schedtest.Actor) {})
	slots := []int{1, 1}
	for i := range worker(2) {
		s.Go("worker", func(a *schedtest.Actor) {
			slots[i] = 0
			n := slots[1-i]
			a.Step("pause")
			a.Choose("seen", n+1)
		})
	}
	s.Lanes(1, slots)
}

func PeerPointer(s *schedtest.Scenario) {
	register(s, func(i worker, slots []int) int {
		p := &i
		return slots[*p^1] + 1
	})
}

func PeerWrite(s *schedtest.Scenario) {
	register(s, func(i worker, slots []int) int {
		slots[1-i] = 7
		return slots[i]
	})
}

func PeerAddress(s *schedtest.Scenario) {
	register(s, func(i worker, slots []int) int {
		p := &slots[1-i]
		return read(p)
	})
}

func PeerLeak(s *schedtest.Scenario) {
	register(s, func(i worker, slots []int) int {
		next := (i + 1) % 2
		return slots[next] + int(next)
	})
}

func PeerFour(s *schedtest.Scenario) {
	collect(s, func(i worker, slots []int) int {
		return slots[(i+1)%2]
	})
}

// Both workers write both rows. A pointer to the other slot remains
// valid through the pause, even if its owner changes the value.
func PeerMixed(s *schedtest.Scenario) {
	s.Go("before", func(*schedtest.Actor) {})
	slots := []int{1, 1}
	for i := range worker(2) {
		s.Go("worker", func(a *schedtest.Actor) {
			p := &slots[i^1]
			slots[i] = 0
			a.Step("pause")
			*p++
			a.Choose("seen", slots[i]+1)
		})
	}
	s.Lanes(1, slots)
}

func PeerIncrement(s *schedtest.Scenario) { type alias = worker; register(s, peerIncrement[alias]) }

func peerIncrement[I ~int](i I, slots []int) int {
	p := &slots[(i+1)%2]
	*p++
	return *p
}

func PeerLeakWrite(s *schedtest.Scenario) {
	register(s, func(i worker, slots []int) int {
		j := i ^ 1
		slots[j] = int(j)
		return slots[i]
	})
}

// An address used before a pause does not survive around a back edge.
func PeerLoop(s *schedtest.Scenario) {
	slots := make([]int, 2)
	for i := range 2 {
		s.Go("worker", func(a *schedtest.Actor) {
			for range 2 {
				slots[1-i]++
				a.Step("pause")
			}
		})
	}
	s.Lanes(0, slots)
}
