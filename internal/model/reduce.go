package model

import (
	"cmp"
	"slices"

	"github.com/loov/schedtest/internal/scheduler"
)

// Include the page number so padded counters 64 words apart need
// not conflict. Collisions only add dependencies.
func resourceBit(addr word) uint64 {
	return 1 << ((addr ^ (addr >> 6) ^ (addr >> 12) ^ (addr >> 18)) & 63)
}

// Access is a union over all possible results of the offered operation.
// Address collisions add dependencies. Heap compaction can renumber
// dynamic objects, so compare successors directly in that case.
func (s *image) access(actor int) scheduler.Access {
	if s.contexts || s.children != 0 {
		return scheduler.Access{Unknown: true}
	}
	label, count := s.offer(actor)
	t := &s.actors[actor]
	var a scheduler.Access
	if t.wake > s.now {
		a.Read |= clockBit
	}
	for _, addr := range []word{t.cond, t.mutex, t.signal} {
		if addr != 0 {
			a.Read |= resourceBit(addr)
		}
	}
	if t.variants == communication {
		cases, _ := s.parked(t).endpoints()
		for _, c := range cases {
			if c.addr == 0 {
				continue
			}
			a.Read |= resourceBit(c.addr+1) | resourceBit(c.addr+2)
			// A rendezvous can update two actors and withdraw all cases of
			// the peer's select. Compare both orders before commuting it.
			if s.load(c.addr) == 0 {
				a.Probe = true
			}
		}
	}
	if count == 0 || a.Probe {
		return a
	}
	if count > 16 {
		return scheduler.Access{Unknown: true}
	}
	if len(s.objects) != s.fixed {
		return scheduler.Access{Probe: true}
	}
	for variant := range count {
		n := s.fork(actor)
		n.tracking = &a
		n.advance(scheduler.Choice{Actor: actor, Variant: variant, Label: label})
		if a.Unknown || n.failure != "" {
			return scheduler.Access{Unknown: true}
		}
		if len(n.objects) != s.fixed {
			return scheduler.Access{Probe: true}
		}
	}
	return a
}

type group struct{ start, end int }

func compareThreads(a, b thread) int {
	return cmp.Or(cmp.Compare(a.frameID, b.frameID), cmp.Compare(a.gate, b.gate),
		cmp.Compare(a.variants, b.variants), cmp.Compare(a.mutex, b.mutex),
		cmp.Compare(a.cond, b.cond), cmp.Compare(a.signal, b.signal),
		cmp.Compare(a.wake, b.wake), cmp.Compare(flag(a.started), flag(b.started)))
}

// Only actors in the same Group with identical initial continuations
// qualify. A live actor index distinguishes the initial registers.
func (p *program) reductions(m *Machine) {
	m.Access = func(state State, id int) scheduler.Access {
		p.mu.Lock()
		defer p.mu.Unlock()
		return p.images[state].access(id)
	}
	if m.Delay != nil {
		m.ClockAccess = func(state State) scheduler.Access {
			p.mu.Lock()
			defer p.mu.Unlock()
			// Expiration can reuse a finished callback slot and enable
			// multiple actors. Never commute across an active deadline.
			if p.images[state].delay() > 0 {
				return scheduler.Access{Unknown: true}
			}
			return scheduler.Access{Read: clockBit}
		}
	}
	m.Unstarted = func(state State, id int) bool {
		p.mu.Lock()
		defer p.mu.Unlock()
		t := &p.images[state].actors[id]
		return len(t.frames) > 0 && !t.started
	}
	if p.children != 0 {
		m.Symmetry = "dynamic goroutines require distinct actor slots"
		return
	}
	if p.indexed != nil {
		p.indexedReduction(m)
		return
	}
	var groups []group
	for _, g := range p.groups {
		initial := p.images[m.Initial].actors[g.start:g.end]
		if slices.IsSortedFunc(initial, compareThreads) && compareThreads(initial[0], initial[len(initial)-1]) == 0 {
			groups = append(groups, g)
		}
	}
	if len(groups) == 0 {
		m.Symmetry = "no identical initial actor group. Declare interchangeable indexed slices with model.Lanes"
		return
	}
	m.Symmetry = "group members have identical initial registers and continuations"
	m.Representative = func(state State, id int) bool {
		p.mu.Lock()
		defer p.mu.Unlock()
		actors := p.images[state].actors
		for _, g := range groups {
			if g.start <= id && id < g.end {
				for _, other := range actors[g.start:id] {
					if compareThreads(other, actors[id]) == 0 {
						return false
					}
				}
			}
		}
		return true
	}
	m.Canonical = func(state State) State {
		p.mu.Lock()
		defer p.mu.Unlock()
		s := p.images[state]
		var n *image
		for _, g := range groups {
			if slices.IsSortedFunc(s.actors[g.start:g.end], compareThreads) {
				continue
			}
			if n == nil {
				n = s.fork(-1)
			}
			slices.SortFunc(n.actors[g.start:g.end], compareThreads)
		}
		if n == nil {
			return state
		}
		return n.freeze()
	}
}
