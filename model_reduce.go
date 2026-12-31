package schedtest

import (
	"bytes"
	"slices"
	"time"

	"github.com/loov/schedtest/internal/search"
)

// resourceBit hashes the page as well as the word offset so padded counters
// can remain independent. Collisions only add dependencies.
func resourceBit(addr int64) uint64 {
	return 1 << ((addr ^ (addr >> 6) ^ (addr >> 12) ^ (addr >> 18)) & 63)
}

// heldLocks stands for the locks that all actors hold, see thread.held. It
// is negative, so it differs from the address of every word.
const heldLocks = -1

// trackRead records that the step read a resource that no Load covers.
func (s *image) trackRead(addr int64) {
	switch {
	case s.tracking == nil:
	case s.exactWords != nil:
		s.exactWords.Reads = append(s.exactWords.Reads, addr)
	default:
		s.tracking.Read |= resourceBit(addr)
	}
}

// trackWrite records that the step wrote a resource that no Store covers.
func (s *image) trackWrite(addr int64) {
	switch {
	case s.tracking == nil:
	case s.exactWords != nil:
		s.exactWords.Writes = append(s.exactWords.Writes, addr)
	default:
		s.tracking.Write |= resourceBit(addr)
	}
}

// access combines dependencies across all outcomes of an offer. When
// compaction can renumber objects, the search compares successors directly.
func (s *image) access(actor int) search.Access {
	if s.contexts || s.children != 0 {
		return search.Access{Unknown: true}
	}
	label, count := s.offer(actor)
	a := s.parkedAccess(&s.actors[actor])
	if count == 0 || a.Probe {
		return a
	}
	if count > 16 {
		return search.Access{Unknown: true}
	}
	if len(s.objects) != 0 {
		return search.Access{Probe: true}
	}
	for variant := range count {
		n := s.fork(actor)
		n.tracking = &a
		n.advance(Choice{Actor: actor, Variant: variant, Label: label})
		n.discardWrites()
		if a.Unknown || n.failure != "" {
			return search.Access{Unknown: true}
		}
		if len(n.objects) != 0 {
			return search.Access{Probe: true}
		}
	}
	return a
}

// parkedAccess covers what a parked actor waits on before its step runs.
func (s *image) parkedAccess(t *thread) search.Access {
	var a search.Access
	if t.wake > s.now {
		a.Read |= clockBit
	}
	for _, addr := range []int64{t.cond, t.mutex, t.signal} {
		if addr != 0 {
			a.Read |= resourceBit(addr)
		}
	}
	if t.variants == communication {
		var buf [4]endpoint
		cases, _ := s.parked(t).endpoints(buf[:0])
		for _, c := range cases {
			if c.addr == 0 {
				continue
			}
			a.Read |= resourceBit(c.addr+1) | resourceBit(c.addr+2)
			// A rendezvous can update two actors and withdraw all cases of
			// the peer's select. Compare both orders before commuting it.
			a.Probe = true
		}
	}
	return a
}

// group bounds a contiguous set of actors registered together.
type group struct{ start, end int }

// compareThreads orders actor continuations for symmetry reduction.
func compareThreads(a, b thread) int {
	x, y := a.key().words(), b.key().words()
	return slices.Compare(x[:], y[:])
}

// sortedActors returns the members of g in an order that is the same for all
// permutations of them, or nil if they already have it. It compares each member
// as if it were the only one, for objects that only one leads to. groups lists
// all groups whose members can trade places.
func (s *image) sortedActors(g group, groups []group) []thread {
	actors := s.actors[g.start:g.end]
	type member struct {
		key   []byte
		actor thread
	}
	members := make([]member, len(actors))
	for i, t := range actors {
		n := s.fork(-1)
		for _, other := range groups {
			clear(n.actors[other.start:other.end])
		}
		n.actors[g.start] = t
		members[i] = member{slices.Clone(n.snapshotKey(n.seal())), t}
	}
	byKey := func(a, b member) int { return bytes.Compare(a.key, b.key) }
	if slices.IsSortedFunc(members, byKey) {
		return nil
	}
	slices.SortStableFunc(members, byKey)
	sorted := make([]thread, len(members))
	for i, m := range members {
		sorted[i] = m.actor
	}
	return sorted
}

// groupChecker tests that the members of g can trade places.
func (p *modelExecution) groupChecker(g group, deadline time.Time) *laneChecker {
	n := g.end - g.start
	return newLaneChecker(p, &lanes{first: g.start, n: n, laneRefs: laneRefs{
		own: make([][]laneWord, n), timers: make([][]laneTimer, n), slots: make([][]laneCell, n),
	}}, true, deadline)
}

// reductions installs the access sets used by partial order reduction and
// the strongest symmetry the scenario allows. A Lanes declaration takes over
// symmetry, and dynamic goroutines rule it out. Otherwise actors merge only
// when their initial continuations match within the same Group, since a
// live actor index distinguishes their registers. When symmetry is limited
// or unavailable, symmetryReason says why for Explain and Explore.
func (p *modelExecution) reductions(m *search.Machine[ModelState]) {
	m.Access = func(state ModelState, id int) search.Access {
		p.mu.Lock()
		defer p.mu.Unlock()
		return p.view(state).access(id)
	}
	if m.Delay != nil {
		m.ClockAccess = func(state ModelState) search.Access {
			p.mu.Lock()
			defer p.mu.Unlock()
			// Expiration can reuse a finished callback slot and enable
			// multiple actors. Never commute across an active deadline.
			if p.view(state).delay() > 0 {
				return search.Access{Unknown: true}
			}
			return search.Access{Read: clockBit}
		}
	}
	if p.children != 0 {
		search.Bind(m).SymmetryReason = "dynamic goroutines require distinct actor slots"
		return
	}
	if p.indexed != nil {
		p.indexedReduction(m)
		return
	}
	var groups []group
	for _, g := range p.groups {
		initial := p.view(m.Initial).actors[g.start:g.end]
		if slices.IsSortedFunc(initial, compareThreads) && compareThreads(initial[0], initial[len(initial)-1]) == 0 {
			groups = append(groups, g)
		}
	}
	if len(groups) == 0 {
		search.Bind(m).SymmetryReason = "no identical initial actor group. Declare interchangeable indexed slices with schedtest.Lanes"
		return
	}
	search.Bind(m).SymmetryReason = "group members have identical initial registers and continuations"
	m.Representative = func(state ModelState, id int) bool {
		p.mu.Lock()
		defer p.mu.Unlock()
		actors := p.view(state).actors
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
	search.Bind(m).TestSymmetry = func(deadline time.Time) func(ModelState) error {
		p.mu.Lock()
		defer p.mu.Unlock()
		var checkers []*laneChecker
		for _, g := range groups {
			checkers = append(checkers, p.groupChecker(g, deadline))
		}
		return p.visitTest(checkers)
	}
	canonical := map[ModelState]ModelState{} // the states that need sortedActors
	m.Canonical = func(state ModelState) (to ModelState) {
		p.mu.Lock()
		defer p.mu.Unlock()
		if to, ok := canonical[state]; ok {
			return to
		}
		s := p.view(state)
		var n *image
		// The address of an object that only an actor leads to depends on the
		// actors before it. If shared memory leads to all objects, the saved
		// states do not depend on the order of the actors.
		private := len(s.objects) > 0 && !s.closed && s.failure == "" && s.flat == nil
		if private {
			defer func() {
				canonical[state] = to
				p.retained += 16
			}()
		}
		for _, g := range groups {
			var sorted []thread
			if private {
				if sorted = s.sortedActors(g, groups); sorted == nil {
					continue
				}
			} else if slices.IsSortedFunc(s.actors[g.start:g.end], compareThreads) {
				continue
			}
			if n == nil {
				n = s.fork(-1)
			}
			if private {
				copy(n.actors[g.start:g.end], sorted)
			} else {
				slices.SortFunc(n.actors[g.start:g.end], compareThreads)
			}
		}
		if n == nil {
			return state
		}
		// The collection in freeze follows the new order. Two equivalent
		// states can still keep different representatives if members of a
		// group share an object that nothing else leads to. That costs an
		// extra visit. Each representative is a permutation of its own
		// state, so different states never merge.
		return n.freeze()
	}
}
