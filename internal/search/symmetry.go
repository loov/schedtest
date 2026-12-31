package search

import (
	"errors"
	"fmt"
	"hash/maphash"
	"math/rand/v2"
	"slices"
	"strings"
	"time"

	"github.com/loov/schedtest/internal/symcheck"
)

// Interchangeable declares that any permutation of these actors and
// their associated data preserves the behavior and checks of m. With
// Symmetry enabled an unstarted actor waits for earlier unstarted peers
// in the group that can run, so first steps follow registration order.
// Later steps remain unrestricted. ReductionDPOR ignores this order and
// uses only the canonical key. Only use this for roles with no distinguished
// member, priority or ordering by actor ID.
//
// Set Actors, Offer and Unstarted before calling it. The first-entry
// rule keeps the Offer and Unstarted passed in here, so replacing them
// later does not change it. It panics if the group has fewer than two
// actors or lies outside 0..Actors-1, or if Offer or Unstarted is nil.
func (m Machine[Snapshot]) Interchangeable(first, count int) Machine[Snapshot] {
	switch {
	case m.Unstarted == nil:
		panic("schedtest: Interchangeable requires Unstarted")
	case m.Offer == nil:
		panic("schedtest: Interchangeable requires Offer")
	case count < 2:
		panic(fmt.Sprintf("schedtest: interchangeable group of %d actors, need at least 2", count))
	case first < 0 || first > m.Actors-count:
		panic(fmt.Sprintf("schedtest: interchangeable actors %d..%d outside 0..%d", first, first+count-1, m.Actors-1))
	}
	source := m.unmodifiedTypedMachine()
	// Without a canonical key the reason lists every group declared here.
	m.bind.describesExchange = m.Canonical == nil || m.bind.describesExchange
	offer, unstarted, previous := m.Offer, m.Unstarted, m.Representative
	// Scans earlier peers, so a group of n costs O(n) per call.
	allowed := func(s Snapshot, id int) bool {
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
		return true
	}
	// Test only the omissions justified by declared groups against the
	// swap proof. A caller can set Representative before or after this
	// declaration and still has to cover all other successors.
	earlier := m.bind.firstEntry
	m.bind.firstEntry = func(s Snapshot, id int) bool {
		return allowed(s, id) && (earlier == nil || earlier(s, id))
	}
	m.Representative = func(s Snapshot, id int) bool {
		return allowed(s, id) && (previous == nil || previous(s, id))
	}
	if m.Canonical == nil {
		m.Canonical = func(s Snapshot) Snapshot { return s }
	}
	m.bind.Exchange = append(m.bind.Exchange[:len(m.bind.Exchange):len(m.bind.Exchange)], ActorRange{first, count})
	if m.bind.describesExchange {
		m.bind.SymmetryReason = exchangeReason(m.bind.Exchange)
	}
	if source != nil {
		m.bindExchange(source, first, count)
	}
	return m
}

// representative reports whether the search follows the step and whether
// a missing step needs a peer with the same canonical successor.
func (m *Machine[S]) representative(s S, actor int) (follow, required bool) {
	follow = actor < 0 || m.Representative == nil || m.Representative(s, actor)
	return follow, follow || m.bind.firstEntry == nil || m.bind.firstEntry(s, actor)
}

// exchangeReason describes groups that only use registration order.
func exchangeReason(groups []ActorRange) string {
	var b strings.Builder
	for i, g := range groups {
		if i > 0 {
			b.WriteString(", ")
		}
		fmt.Fprintf(&b, "%d..%d", g.first, g.first+g.count-1)
	}
	return "actors " + b.String() + " use registration order on first entry"
}

// actorRange identifies a contiguous group of interchangeable actors.
type ActorRange struct{ first, count int }

// verifyExchange follows pairs of schedules from the root to check each
// generating swap independently of first-use pruning. Checks need no
// comparison because verify calls this only after the exhaustive search
// passed every reachable state on both sides. sampleSymmetry follows some of
// the pairs instead.
func VerifyExchange[Snapshot comparable](m Machine[Snapshot]) (map[Snapshot]Snapshot, error) {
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
	join := func(a, b Snapshot) {
		x, y := find(a), find(b)
		if x != y {
			parent[y] = x
		}
	}
	for _, g := range m.bind.Exchange {
		if err := m.verifySwaps(g, join); err != nil {
			return nil, err
		}
	}
	for k := range parent {
		parent[k] = find(k)
	}
	return parent, nil
}

// A compiled lane declaration needs the same swap proof as the model.
// Its generated key and representative have their own checks. Keep
// the swap proof independent of the merges those callbacks permit.
func (m Machine[Snapshot]) verifySwaps(g ActorRange, join func(Snapshot, Snapshot)) error {
	type pair struct{ a, b Snapshot }
	for left := g.first; left < g.first+g.count-1; left++ {
		pairs := map[Snapshot]Snapshot{}
		// An explicit stack keeps deep state spaces off the call stack.
		stack := []pair{{m.Initial, m.Initial}}
		for len(stack) > 0 {
			p := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			a, b := p.a, p.b
			if other, ok := pairs[a]; ok {
				if other != b {
					return SwapError(left, "state identity")
				}
				continue
			}
			pairs[a] = b
			if join != nil {
				join(a, b)
			}
			err := m.swapSteps(a, b, left, func(c, d Choice) error {
				stack = append(stack, pair{m.Resume(a, c), m.Resume(b, d)})
				return nil
			})
			if err != nil {
				return err
			}
		}
	}
	return nil
}

type SwapViolation struct {
	Left int
	what string
}

func (e SwapViolation) Error() string {
	return fmt.Sprintf("schedtest: swapping actors %d and %d changes %s", e.Left, e.Left+1, e.what)
}

func SwapError(left int, what string) error {
	return SwapViolation{left, what}
}

// swapSteps calls visit with each choice of a and the one of b that corresponds
// to it if the actors left and left+1 trade places. Corresponding
// states must agree on enabled choices and clock steps. A choice of one
// of the swapped actors or its slot corresponds to that of the other, and
// any other choice to the same one.
func (m *Machine[Snapshot]) swapSteps(a, b Snapshot, left int, visit func(c, d Choice) error) error {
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
			return SwapError(left, "enabled choices")
		}
		var same []int
		if lanes := m.bind.compiledLanes; n > 1 && lanes != nil && lanes.transfers != nil {
			from, to := lanes.variants(a, i), lanes.variants(b, j)
			if len(from) != 0 || len(to) != 0 {
				if len(from) != n || len(to) != n {
					return SwapError(left, "enabled choices")
				}
				same = MatchVariants(from, to, left, lanes.groups[0].first)
				if same == nil {
					return SwapError(left, "enabled choices")
				}
			}
		} else if x, ok := any(a).(ModelState); ok && n > 1 && m.bind.Managed != nil && m.bind.Managed.Indexed() {
			if same = m.bind.Managed.SwapVariants(x, any(b).(ModelState), i, j, left); same == nil {
				return SwapError(left, "enabled choices")
			}
		}
		for v := range n {
			w := v
			if same != nil {
				w = same[v]
			}
			if err := visit(Choice{Actor: i, Label: l, Variant: v}, Choice{Actor: j, Label: r, Variant: w}); err != nil {
				return err
			}
		}
	}
	if m.Delay != nil {
		d := m.Delay(a)
		if !sameClockStep(d, m.Delay(b)) {
			return SwapError(left, "clock")
		}
		if d > 0 {
			c := Choice{Actor: -1, Delay: d}
			return visit(c, c)
		}
	}
	return nil
}

// outOfTime and outOfBytes are what a test reports if a limit ends it.
const (
	OutOfTime  = "the time limit ended the test of the symmetry"
	outOfBytes = "MaxBytes ended the test of the symmetry"
)

// past reports whether the time limit has run out. A zero deadline never does.
func Past(deadline time.Time) bool { return !deadline.IsZero() && !time.Now().Before(deadline) }

// stateError returns what the checks say about one state.
func (m *Machine[Snapshot]) stateError(s Snapshot) error {
	if m.Check != nil {
		if err := m.Check(s); err != nil {
			return err
		}
	}
	if m.Terminal != nil && len(Offers(m, s)) == 0 {
		return m.Terminal(s)
	}
	return nil
}

// untestable tells why a search may not merge states, although the machine has
// a canonical key. The test of a compiled machine knows only the callbacks that
// the model made.
func (m *Machine[Snapshot]) untestable() string {
	p := m.bind.Managed
	if m.bind.Untested || p == nil || m.bind.Built == nil || symcheck.States <= 0 {
		return ""
	}
	if name := m.changed(m.bind.Built, InWalk); name != "" {
		return "the test of the symmetry does not know the replaced Machine." + name
	}
	return p.Asymmetry()
}

// withoutSymmetry repeats a search that did the work in done. Both together
// keep to the limits of the options. If the first one used them up, it returns
// done as an incomplete search and false.
func (m Machine[Snapshot]) withoutSymmetry(o Options, deadline time.Time, done Stats, why string) (st Stats, repeated bool, err error) {
	o.Symmetry, o.Auto = false, false
	if Validate(&m, o) != nil {
		o.Reduction = ReductionNone // such as Access for more than 64 actors
	}
	if !o.spend(deadline, done) {
		done.Complete, done.BoundComplete = false, false
		done.SymmetryDropped = why
		return done, false, nil
	}
	st, err = m.retry(o, done)
	st.SymmetryDropped = why
	return st, true, err
}

// sampleSteps returns how many steps the test may take after a search that took
// that many. The full graph has up to n! times as many for n actors, and a wrong
// key can show in few of them. Out of 65 wrong keys for two actors, a test with
// the steps of the search missed about 30, with four times as many about 4 and
// with six times as many none. With more actors some still pass. Large searches
// would take too long, so the factor falls from 8 to 1 between 12,500 and 100,000
// steps. The limit counts steps and not time, so that a test finds the same each
// time it runs.
func sampleSteps(steps int) int {
	return max(steps, min(8*steps, 100_000), SampleFloor)
}

// sampleFloor is the least number of steps for the test of the keys and for each
// swap of two actors.
const SampleFloor = 1000

// reservoir holds what a sample can visit next. It keeps limit elements, a random
// choice of all that were added and not taken, so that take returns each of
// these with the same probability as if it kept them all.
type reservoir[T any] struct {
	random *rand.Rand
	limit  int
	open   []T
	total  int
}

func (f *reservoir[T]) add(x T) {
	f.total++
	if len(f.open) == f.total-1 && len(f.open) < f.limit {
		f.open = append(f.open, x)
	} else if i := f.random.IntN(f.total); i < len(f.open) {
		f.open[i] = x
	}
}

func (f *reservoir[T]) take() T {
	i, last := f.random.IntN(len(f.open)), len(f.open)-1
	x := f.open[i]
	f.open[i], f.open = f.open[last], f.open[:last]
	f.total--
	return x
}

// symmetrySample tests the symmetry of a machine on part of its graph. It keeps
// 64-bit hashes of the states that it has seen, which are smaller than the
// states. If two states ever share a hash, the test can miss a difference or
// report one that is not there. The latter only costs a search without symmetry.
type symmetrySample[S comparable] struct {
	*Machine[S]
	random *rand.Rand
	steps  int // left to take
	stop   func() error
}

func (x *symmetrySample[S]) resume(s S, c Choice) (S, error) {
	if err := x.stop(); err != nil {
		return s, err
	}
	x.steps--
	return x.Resume(s, c), nil
}

// sampleSymmetry checks a declared symmetry after a successful search
// of a value machine. It cannot rename the actors in a caller's state,
// so it walks part of the graph without reductions and compares each state
// with the first one that has its key. With Interchangeable it also spends
// half of its steps on pairs of states whose actors trade places.
//
// It returns a difference as an asymmetry. A test that a limit cuts says nothing
// about the rest, so that is an asymmetry too. What the test keeps does not
// count toward the storage limit, but what its steps add to StorageBytes does.
func (m Machine[Snapshot]) sampleSymmetry(done Stats, deadline time.Time, storage *storageBudget) (err error) {
	if symcheck.States <= 0 {
		return nil
	}
	defer func() {
		if err != nil && !Has[*Asymmetry](err) {
			err = &Asymmetry{What: err.Error()}
		}
	}()
	defer CatchPanic(&err)
	x := symmetrySample[Snapshot]{Machine: &m, random: rand.New(rand.NewPCG(1, 2)), steps: sampleSteps(done.Steps)}
	// The search looks at its limits before each step too.
	x.stop = func() error {
		if Past(deadline) {
			return &Asymmetry{OutOfTime, true}
		}
		if storage.check() != nil {
			return &Asymmetry{outOfBytes, true}
		}
		return nil
	}
	// The full graph has about as many steps for each state as the search, or
	// more if Representative left some out.
	visits := int(float64(x.steps)*float64(done.States)/float64(max(done.Steps, 1))) + symcheck.States
	swaps := 0
	for _, g := range m.bind.Exchange {
		swaps += g.count - 1
	}
	if swaps > 0 {
		// The search needs few steps when it holds back actors that have not
		// started, so each swap gets sampleFloor whatever the search took.
		half := x.steps / 2
		x.steps = half + max(x.steps-half, swaps*SampleFloor)
		for _, g := range m.bind.Exchange {
			for left := g.first; left < g.first+g.count-1; left++ {
				// A swap with few states leaves its steps to the others.
				if err := x.swap(left, x.steps-(x.steps-half)/swaps, visits); err != nil {
					return err
				}
				swaps--
			}
		}
	}
	return x.keys(visits)
}

var errSwapDone = errors.New("swap sample complete")

// swap follows pairs of states that differ in the places of the actors left and
// left+1 until only the given number of steps is left.
func (x *symmetrySample[S]) swap(left, until, visits int) error {
	type pair struct{ a, b S }
	open := reservoir[pair]{random: x.random, limit: visits}
	open.add(pair{x.Initial, x.Initial})
	start := maphash.Comparable(Seed, x.Initial)
	pairs := map[uint64]uint64{start: start}
	for len(open.open) > 0 && x.steps > until {
		p := open.take()
		err := x.swapSteps(p.a, p.b, left, func(c, d Choice) error {
			if p.a == p.b && c.Actor == left+1 {
				return nil // the step of left led to the same pair
			}
			both := p.a != p.b || c != d
			if x.steps <= until || both && x.steps == until+1 {
				return errSwapDone
			}
			a, err := x.resume(p.a, c)
			if err != nil {
				return err
			}
			b := a
			if both {
				if b, err = x.resume(p.b, d); err != nil {
					return err
				}
			}
			// Trading the actors again leads back, so the pair stands for
			// its reverse too.
			i, j := maphash.Comparable(Seed, a), maphash.Comparable(Seed, b)
			was, known := pairs[i]
			back, reverse := pairs[j]
			if known && was != j || reverse && back != i {
				return SwapError(left, "state identity")
			}
			// The checks apply to the initial state too after a step back.
			if (!known || i == start) && (x.stateError(a) != nil || x.stateError(b) != nil) {
				return SwapError(left, "the checks")
			}
			if !known {
				pairs[i], pairs[j] = j, i
				open.add(pair{a, b})
			}
			return nil
		})
		if errors.Is(err, errSwapDone) {
			return nil
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// keys compares states that have one canonical key. They have to lead to states
// with the same keys.
func (x *symmetrySample[S]) keys(visits int) error {
	type sorted struct {
		next  uint64 // a hash of the keys that follow
		delay time.Duration
	}
	first := map[uint64]sorted{}
	start := maphash.Comparable(Seed, x.Initial)
	seen := map[uint64]bool{start: true}
	open := reservoir[S]{random: x.random, limit: visits}
	open.add(x.Initial)
	var offers []alternative
	var all, followed, required []uint64
	for len(open.open) > 0 && x.steps > 0 {
		s := open.take()
		offers, all, followed = x.appendOffers(offers[:0], &s), all[:0], followed[:0]
		required = required[:0]
		var is sorted
		for _, a := range offers {
			c := a.Choice
			if c.Actor < 0 {
				is.delay = c.Delay
			}
			follow, need := x.representative(s, c.Actor)
			for c.Variant = range a.Count {
				if x.steps == 0 {
					return nil
				}
				next, err := x.resume(s, c)
				if err != nil {
					return err
				}
				key := maphash.Comparable(Seed, x.Canonical(next))
				all = append(all, key)
				if follow {
					followed = append(followed, key)
				} else if need {
					required = append(required, key)
				}
				h := maphash.Comparable(Seed, next)
				if !seen[h] || h == start { // as in swap
					if failure := x.stateError(next); failure != nil {
						return fmt.Errorf("a state that the search left out fails: %s", failure)
					}
				}
				if !seen[h] {
					seen[h] = true
					open.add(next)
				}
			}
		}
		slices.Sort(all)
		all = slices.Compact(all)
		if len(required) > 0 {
			slices.Sort(followed)
			for _, key := range required {
				if _, ok := slices.BinarySearch(followed, key); !ok {
					return errors.New("schedtest: Representative leaves out a step that no other actor stands for")
				}
			}
		}
		for _, key := range all {
			is.next = maphash.Comparable(Seed, [2]uint64{is.next, key})
		}
		key := maphash.Comparable(Seed, x.Canonical(s))
		if was, ok := first[key]; !ok {
			first[key] = is
		} else if was.next != is.next {
			return errors.New("states with one canonical key lead to different states")
		} else if was.delay != is.delay {
			return errors.New("states with one canonical key have different clock steps")
		}
	}
	return nil
}

// asymmetry stops a walk that could miss a failure, because renaming the
// workers changes what the program does or the search skipped too much.
// Explore then searches without merging. An error would reject programs that
// never look at the difference.
type Asymmetry struct {
	What string
	Cut  bool // a limit ended the test, which found nothing
}

func (e *Asymmetry) Error() string { return e.What }

// variantID tells what one variant of a suspended operation does, apart from
// the order in which the variants are listed.
type VariantID struct {
	Number int // of a choice, or of the case in a channel operation
	Lane   int // that the choice selects, or -1
	Peer   int // the peer of a signal or transfer, or owner of a deadline, or -1
	Other  int // the case of the peer
}

// Match by the destination of a choice. Peers move with their workers,
// so a transfer can have a different variant number after the swap.
func MatchVariants(from, to []VariantID, left, first int) []int {
	swap := func(x, left int) int {
		switch x {
		case left:
			return left + 1
		case left + 1:
			return left
		}
		return x
	}
	var out []int
	for _, v := range from {
		v.Peer = swap(v.Peer, left)
		if v.Lane >= 0 {
			v.Lane = swap(v.Lane, left-first)
			v.Number = v.Lane
		}
		w := slices.Index(to, v)
		if w < 0 {
			return nil
		}
		out = append(out, w)
	}
	return out
}

func GroupRange(first, count int) ActorRange { return ActorRange{first, count} }
