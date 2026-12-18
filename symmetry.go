package schedtest

import "fmt"

// Interchangeable declares that any permutation of these actors and
// their associated data preserves the behavior and checks of m. With
// Symmetry enabled an unstarted actor waits for earlier unstarted peers
// in the group that can run, so first steps follow registration order.
// Later steps remain unrestricted. Only use this for roles with no
// distinguished member, priority or ordering by actor ID.
func (m Machine[Snapshot]) Interchangeable(first, count int) Machine[Snapshot] {
	if first < 0 || count < 2 || first > m.Actors-count || m.Unstarted == nil || m.Offer == nil {
		panic("schedtest: expected a group of unstarted actors")
	}
	if m.Canonical == nil {
		m.symmetryReason = fmt.Sprintf("actors %d..%d use registration order on first entry", first, first+count-1)
	}
	offer, unstarted, previous := m.Offer, m.Unstarted, m.Representative
	m.Representative = func(s Snapshot, id int) bool {
		if first <= id && id < first+count && unstarted(s, id) {
			for j := first; j < id; j++ {
				if !unstarted(s, j) {
					continue
				}
				if _, n := offer(s, j); n > 0 {
					return false
				}
			}
		}
		return previous == nil || previous(s, id)
	}
	if m.Canonical == nil {
		m.Canonical = func(s Snapshot) Snapshot { return s }
	}
	m.exchange = append(m.exchange[:len(m.exchange):len(m.exchange)], actorRange{first, count})
	return m
}

// actorRange identifies a contiguous group of interchangeable actors.
type actorRange struct{ first, count int }

// verifyExchange follows pairs of schedules from the root to check each
// generating swap independently of first-use pruning.
func (m Machine[Snapshot]) verifyExchange() (map[Snapshot]Snapshot, error) {
	parent := make(map[Snapshot]Snapshot)
	find := func(s Snapshot) Snapshot {
		for {
			p, ok := parent[s]
			if !ok || p == s {
				return s
			}
			s = p
		}
	}
	for _, g := range m.exchange {
		for left := g.first; left < g.first+g.count-1; left++ {
			pairs := map[Snapshot]Snapshot{}
			var visit func(Snapshot, Snapshot) error
			visit = func(a, b Snapshot) error {
				if other, ok := pairs[a]; ok {
					if other != b {
						return fmt.Errorf("schedtest: swapping actors %d and %d changes state identity", left, left+1)
					}
					return nil
				}
				pairs[a] = b
				x, y := find(a), find(b)
				if x != y {
					parent[y] = x
				}
				for i := range m.Actors {
					j := i
					if i == left {
						j++
					} else if i == left+1 {
						j--
					}
					l, n := m.Offer(a, i)
					r, k := m.Offer(b, j)
					if n != k {
						return fmt.Errorf("schedtest: swapping actors %d and %d changes enabled choices", left, left+1)
					}
					for v := range n {
						if err := visit(m.Resume(a, Choice{Actor: i, Label: l, Variant: v}), m.Resume(b, Choice{Actor: j, Label: r, Variant: v})); err != nil {
							return err
						}
					}
				}
				if m.Delay != nil {
					d := m.Delay(a)
					if d != m.Delay(b) {
						return fmt.Errorf("schedtest: swapping actors changes clock")
					}
					if d > 0 {
						c := Choice{Actor: -1, Delay: d}
						return visit(m.Resume(a, c), m.Resume(b, c))
					}
				}
				return nil
			}
			if err := visit(m.Initial, m.Initial); err != nil {
				return nil, err
			}
		}
	}
	for k := range parent {
		parent[k] = find(k)
	}
	return parent, nil
}
