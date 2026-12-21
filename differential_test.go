package schedtest

import (
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"sync"
	"testing"
	"time"
)

// randomState holds three actors' program counters, shared cells and the
// number of clock advances.
type randomState struct {
	PC   [3]uint8
	Data [3]uint8
	T    uint8
}

// randomOp is one step of a random actor.
type randomOp struct {
	kind    randomKind
	r, w, k uint8
}

type randomKind uint8

const (
	opAdd      randomKind = iota // Data[w] = Data[r] + k
	opStore                      // Data[w] = k, without reading
	opTake                       // wait until Data[r] is set, then clear Data[w]
	opIndirect                   // Data[Data[r]] = k
	opPick                       // Data[w+variant] = k + 1
	opLock                       // wait until Data[r] is clear, then set it
	opSkip                       // skip the next step if Data[r] is set
	opGrow                       // Data[w] = variant, one variant more if Data[r] is set
	opKinds
)

// randomProgram is a program for three actors and an optional clock.
type randomProgram struct {
	ops    [3][]randomOp
	loops  [3]bool // start over after the last step
	clock  bool
	probes bool // declare Probe for opIndirect instead of its cells
	equal  int  // the first actor whose steps all later actors share
}

// newRandomProgram derives every feature from the seed, so a seed names one
// program.
func newRandomProgram(seed uint64) randomProgram {
	rng := rand.New(rand.NewPCG(seed, 1))
	p := randomProgram{clock: rng.IntN(3) == 0, probes: rng.IntN(3) == 0, equal: min(rng.IntN(6), 2)}
	loops := rng.IntN(2) == 0
	for i := range p.ops {
		for range 1 + rng.IntN(3) {
			p.ops[i] = append(p.ops[i], randomOp{randomKind(rng.IntN(int(opKinds))), uint8(rng.IntN(3)), uint8(rng.IntN(3)), uint8(rng.IntN(3))})
		}
		p.loops[i] = loops && rng.IntN(4) != 0
	}
	for i := p.equal + 1; i < len(p.ops); i++ {
		p.ops[i], p.loops[i] = p.ops[p.equal], p.loops[p.equal]
	}
	return p
}

func (p *randomProgram) offer(s randomState, i int) (string, int) {
	if int(s.PC[i]) == len(p.ops[i]) {
		return "", 0
	}
	switch op := p.ops[i][s.PC[i]]; {
	case op.kind == opTake && s.Data[op.r] == 0, op.kind == opLock && s.Data[op.r] != 0:
		return "", 0
	case op.kind == opPick, op.kind == opGrow && s.Data[op.r] != 0:
		return "pick", 2
	}
	return "step", 1
}

// step runs one choice and lists the cells it read and wrote.
func (p *randomProgram) step(s randomState, c Choice) (next randomState, reads, writes []int64) {
	read := func(cell uint8) uint8 { reads = append(reads, int64(cell)); return s.Data[cell] }
	write := func(cell, v uint8) { writes = append(writes, int64(cell)); s.Data[cell] = v }
	if c.Actor < 0 {
		s.T++
		write(0, read(0)^1)
		return s, reads, writes
	}
	op := p.ops[c.Actor][s.PC[c.Actor]]
	pc := int(s.PC[c.Actor]) + 1
	switch op.kind {
	case opAdd:
		write(op.w, (read(op.r)+op.k)%4)
	case opStore:
		write(op.w, op.k)
	case opTake:
		read(op.r)
		write(op.w, 0)
	case opIndirect:
		write(read(op.r)%3, op.k)
	case opPick:
		write((op.w+uint8(c.Variant))%3, op.k+1)
	case opLock:
		read(op.r)
		write(op.r, 1)
	case opGrow:
		read(op.r)
		write(op.w, uint8(c.Variant))
	case opSkip:
		if read(op.r) != 0 {
			pc = min(pc+1, len(p.ops[c.Actor]))
		}
	}
	if p.loops[c.Actor] && pc == len(p.ops[c.Actor]) {
		pc = 0
	}
	s.PC[c.Actor] = uint8(pc)
	return s, reads, writes
}

// machine declares the cells of each step, including the guards of actors
// that cannot run.
func (p *randomProgram) machine() Machine[randomState] {
	m := Machine[randomState]{Actors: 3, Offer: p.offer,
		Resume: func(s randomState, c Choice) randomState { next, _, _ := p.step(s, c); return next },
		Access: func(s randomState, i int) (a Access) {
			if int(s.PC[i]) == len(p.ops[i]) {
				return a
			}
			op := p.ops[i][s.PC[i]]
			if p.probes && op.kind == opIndirect {
				return Access{Probe: true}
			}
			for v := range 2 {
				// Steps with one variant ignore the second.
				_, reads, writes := p.step(s, Choice{Actor: i, Variant: v})
				for _, cell := range reads {
					a.Read |= 1 << cell
				}
				for _, cell := range writes {
					a.Write |= 1 << cell
				}
			}
			return a
		}}
	if p.clock {
		// Actor 0 starts the clock, and stops it by starting over.
		m.Delay = func(s randomState) time.Duration {
			if s.PC[0] > 0 && s.T < 2 {
				return 1
			}
			return 0
		}
		m.ClockAccess = func(randomState) Access { return Access{Unknown: true} }
	}
	m.Canonical = func(s randomState) randomState { slices.Sort(s.PC[p.equal:]); return s }
	m.Mutation = &Mutation[randomState]{
		Offer:  func(s *randomState, i int) (string, int) { return m.Offer(*s, i) },
		Access: func(s *randomState, i int) Access { return m.Access(*s, i) },
		Apply:  func(s *randomState, c Choice) { *s = m.Resume(*s, c) },
		Bind: func(j *Journal, s *randomState) {
			for i := range s.Data {
				TrackPart(j, &s.Data[i])
			}
			TrackPart(j, &s.T)
			for i := range s.PC {
				TrackPart(j, &s.PC[i])
			}
		},
	}
	return m
}

// recorded returns a machine that records the cells of its own steps. Like
// a collected heap, it numbers the cells by state, so a step can move them.
func (p *randomProgram) recorded() Machine[randomState] {
	m := p.machine()
	m.recordResume = func(_ func(randomState, Choice) randomState, rec *stepRecord) func(randomState, Choice) randomState {
		return func(s randomState, c Choice) randomState {
			next, reads, writes := p.step(s, c)
			shift := func(s randomState) int64 { return int64(s.Data[1] & 1) }
			address := func(dst, cells []int64) []int64 {
				dst = dst[:0]
				for _, cell := range cells {
					dst = append(dst, (cell+shift(s))%3)
				}
				slices.Sort(dst)
				return dst
			}
			// Reuse the buffers, as the interpreter does.
			rec.words = wordSet{address(rec.words.reads, reads), address(rec.words.writes, writes)}
			rec.access = Access{exact: &rec.words}
			if p.probes && c.Actor >= 0 && p.ops[c.Actor][s.PC[c.Actor]].kind == opIndirect {
				rec.words = wordSet{rec.words.reads[:0], rec.words.writes[:0]}
				rec.access.Probe = true
			}
			rec.moved = shift(s) != shift(next)
			return next
		}
	}
	return m
}

// withStateIDs numbers states in the order the search asks for them.
func withStateIDs(m Machine[randomState]) Machine[randomState] {
	ids := map[randomState]uint32{}
	m.stateID = func(s randomState) uint32 {
		id, ok := ids[s]
		if !ok {
			id = uint32(len(ids))
			ids[s] = id
		}
		return id
	}
	return m
}

// withGoal asks the search for a witness of one state.
func withGoal(m Machine[randomState], want randomState) Machine[randomState] {
	m.goals = []goal[randomState]{{"goal", func(s randomState) bool { return s == want }}}
	return m
}

// reach finds the states after a step and the terminal states without the
// search engine. It also returns the state it found last.
func reach[S comparable](m Machine[S]) (reached, terminal map[S]bool, last S) {
	reached, terminal = map[S]bool{}, map[S]bool{}
	for queue := []S{m.Initial}; len(queue) > 0; {
		s := queue[0]
		queue = queue[1:]
		offers := m.offers(s)
		if len(offers) == 0 {
			terminal[s] = true
		}
		for _, a := range offers {
			for v := range a.count {
				a.choice.Variant = v
				if next := m.Resume(s, a.choice); !reached[next] {
					reached[next], last = true, next
					queue = append(queue, next)
				}
			}
		}
	}
	return reached, terminal, last
}

// explored returns the states a search checks and the terminal ones. It
// resumes a checkpoint until the search is done.
func explored(m Machine[randomState], o Options) (reached, terminal map[randomState]bool, err error) {
	reached, terminal = map[randomState]bool{}, map[randomState]bool{}
	var mu sync.Mutex
	add := func(set map[randomState]bool) func(randomState) error {
		return func(s randomState) error {
			mu.Lock()
			defer mu.Unlock()
			set[s] = true
			return nil
		}
	}
	m.Check, m.Terminal = add(reached), add(terminal)
	o.MaxSteps = 1 << 20
	st, err := m.Explore(o)
	if cp := o.Checkpoint; err == nil && cp != nil {
		// Continue from saved data, as another process does.
		data, err := cp.MarshalBinary()
		if err != nil {
			return nil, nil, err
		}
		o.Checkpoint = &Checkpoint{ID: cp.ID}
		if err := o.Checkpoint.UnmarshalBinary(data); err != nil {
			return nil, nil, err
		}
	}
	for err == nil && o.Checkpoint != nil && !o.Checkpoint.Done() {
		st, err = m.Explore(o)
	}
	if err == nil && !st.Complete && o.PreemptionBound == nil {
		err = fmt.Errorf("incomplete: %+v", st)
	}
	return reached, terminal, err
}

// check compares search modes with plain reachability. The reductions run on
// every program, and all adds the modes that share more of their code.
func (p *randomProgram) check(all bool) error {
	m := p.machine()
	reached, terminal, last := reach(m)
	chunks := func(o Options) Options {
		o.Checkpoint, o.MaxRuns = &Checkpoint{ID: "random"}, 1+len(reached)/4
		return o
	}
	canonical := func(set map[randomState]bool) map[randomState]bool {
		out := map[randomState]bool{}
		for s := range set {
			out[m.Canonical(s)] = true
		}
		return out
	}
	type mode struct {
		name string
		m    Machine[randomState]
		o    Options
	}
	modes := []mode{
		{"unreduced", m, Options{}},
		{"seed", m, Options{Seed: 3, Coverage: true}},
		{"loose bound", m, Options{PreemptionBound: new(100)}},
		{"partial order", m, Options{Reduction: ReductionPartialOrder}},
		{"partial order with IDs", withStateIDs(m), Options{Reduction: ReductionPartialOrder}},
		{"recorded partial order", p.recorded(), Options{Reduction: ReductionPartialOrder}},
		{"recorded partial order with IDs", withStateIDs(p.recorded()), Options{Reduction: ReductionPartialOrder}},
		{"parallel partial order", m, Options{Reduction: ReductionPartialOrder, Workers: 3}},
		{"dynamic order", m, Options{Reduction: ReductionDynamicOrder}},
		{"dynamic order with IDs", withStateIDs(m), Options{Reduction: ReductionDynamicOrder}},
		{"DPOR", m, Options{Reduction: ReductionDPOR}},
		{"symmetry", m, Options{Symmetry: true}},
		{"DPOR with symmetry", m, Options{Reduction: ReductionDPOR, Symmetry: true}},
	}
	if all {
		modes = append(modes, []mode{
			{"chunks", m, chunks(Options{})},
			{"seeded chunks", m, chunks(Options{Seed: 3, Coverage: true})},
			{"compact", m, Options{Compact: true}},
			{"compact with symmetry", m, Options{Compact: true, Symmetry: true}},
			{"goal", withGoal(m, last), Options{}},
			{"goal in chunks", withGoal(m, last), chunks(Options{})},
			{"goal under partial order", withGoal(m, last), Options{Reduction: ReductionPartialOrder}},
			{"goal under DPOR", withGoal(m, last), Options{Reduction: ReductionDPOR}},
		}...)
	}
	for _, mode := range modes {
		if mode.o.Symmetry && (p.equal == 2 || p.equal == 0 && p.clock) {
			// The clock depends on actor 0, so it cannot swap with others.
			continue
		}
		r, end, err := explored(mode.m, mode.o)
		if err != nil {
			return fmt.Errorf("%s: %w\n%+v", mode.name, err, *p)
		}
		same := maps.Equal(end, terminal)
		if mode.o.Symmetry {
			same = maps.Equal(canonical(end), canonical(terminal))
		}
		// DPOR may skip intermediate states.
		if mode.o.Reduction != ReductionDPOR {
			if mode.o.Symmetry {
				same = same && maps.Equal(canonical(r), canonical(reached))
			} else {
				same = same && maps.Equal(r, reached)
			}
		}
		if !same {
			return fmt.Errorf("%s: reached %d of %d states and %d of %d terminal states\n%+v",
				mode.name, len(r), len(reached), len(end), len(terminal), *p)
		}
	}
	if p.loops != [3]bool{} {
		return nil
	}
	// A tight bound cuts paths. Merging states may not cut any more.
	for bound := range 3 {
		merged, end, err := explored(m, Options{PreemptionBound: &bound})
		if err != nil {
			return err
		}
		reached, terminal, err := explored(m, Options{PreemptionBound: &bound, Exhaustive: true})
		if err != nil {
			return err
		}
		if !maps.Equal(merged, reached) || !maps.Equal(end, terminal) {
			return fmt.Errorf("bound %d: reached %d of %d states\n%+v", bound, len(merged), len(reached), *p)
		}
		if !all {
			continue
		}
		for name, o := range map[string]Options{
			"chunks":    chunks(Options{PreemptionBound: &bound}),
			"iterative": {PreemptionBound: &bound, Iterative: true},
		} {
			got, end, err := explored(m, o)
			if err != nil {
				return fmt.Errorf("bound %d, %s: %w\n%+v", bound, name, err, *p)
			}
			if !maps.Equal(got, reached) || !maps.Equal(end, terminal) {
				return fmt.Errorf("bound %d, %s: reached %d of %d states\n%+v", bound, name, len(got), len(reached), *p)
			}
		}
	}
	return nil
}

// TestRandomReductions compares each reduction with the unreduced state
// space on random programs with blind writes, guards, variants, clocks and
// cycles.
func TestRandomReductions(t *testing.T) {
	seeds := uint64(1000)
	if testing.Short() {
		seeds = 100
	}
	for seed := range seeds {
		p := newRandomProgram(seed)
		if err := p.check(seed%10 == 0); err != nil {
			t.Fatalf("seed %d: %v", seed, err)
		}
	}
}

// FuzzRandomReductions runs TestRandomReductions on other programs.
func FuzzRandomReductions(f *testing.F) {
	f.Add(uint64(0))
	f.Fuzz(func(t *testing.T, seed uint64) {
		p := newRandomProgram(seed)
		if err := p.check(true); err != nil {
			t.Fatal(err)
		}
	})
}

// TestRareReductions checks programs that need a rule which random
// programs exercise too seldom.
func TestRareReductions(t *testing.T) {
	for name, p := range map[string]randomProgram{
		// Dynamic order has to explore an actor that slept on an earlier
		// visit of the state.
		"awake on revisit": {
			ops: [3][]randomOp{
				{{opPick, 2, 2, 2}, {opPick, 0, 2, 1}, {opStore, 1, 1, 1}},
				{{opPick, 1, 0, 1}, {opPick, 0, 0, 2}, {opIndirect, 2, 0, 2}},
				{{opStore, 1, 2, 2}, {opLock, 0, 1, 2}},
			},
			loops: [3]bool{true, true, true},
			equal: 2,
		},
		// DPOR knows nothing about the rest of a cycle it is still in.
		"open cycle": {
			ops: [3][]randomOp{
				{{opStore, 0, 1, 1}, {opTake, 1, 2, 2}},
				{{opSkip, 0, 1, 1}},
				{{opLock, 0, 0, 1}, {opIndirect, 0, 0, 0}, {opAdd, 1, 1, 0}},
			},
			loops:  [3]bool{true, false, true},
			probes: true,
			equal:  2,
		},
		// DPOR has to back out of steps above one with unlisted accesses.
		"late probe": {
			ops: [3][]randomOp{
				{{opLock, 1, 1, 0}},
				{{opAdd, 2, 0, 2}},
				{{opStore, 0, 0, 2}, {opIndirect, 1, 1, 1}},
			},
			probes: true,
			equal:  2,
		},
		// DPOR cannot reuse the accesses of a symmetric state, which name
		// the actors in another order.
		"renamed actors": {
			ops: [3][]randomOp{
				{{opSkip, 0, 0, 1}, {opAdd, 0, 0, 2}, {opLock, 1, 0, 0}, {opTake, 0, 1, 2}},
				{{opSkip, 0, 0, 1}, {opAdd, 0, 0, 2}, {opLock, 1, 0, 0}, {opTake, 0, 1, 2}},
				{{opSkip, 0, 0, 1}, {opAdd, 0, 0, 2}, {opLock, 1, 0, 0}, {opTake, 0, 1, 2}},
			},
		},
	} {
		if err := p.check(true); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// TestRandomNative compares the states the native runner reaches with the
// value search, with and without a preemption bound.
func TestRandomNative(t *testing.T) {
	for seed := range uint64(100) {
		p := newRandomProgram(seed)
		if p.clock && seed >= 20 {
			continue // clocks add many paths, and each one replays
		}
		m := p.machine()
		for _, o := range []Options{{}, {PreemptionBound: new(0)}, {PreemptionBound: new(1)}} {
			want, _, err := explored(m, o)
			if err != nil {
				t.Fatal(err)
			}
			got := map[randomState]bool{}
			_, err = search(t, func(r *Run) {
				var s randomState
				for i := range p.ops {
					r.Go(func(a *Actor) {
						for int(s.PC[i]) < len(p.ops[i]) {
							v := a.Await("step", func() int { _, n := p.offer(s, i); return n })
							if v < 0 {
								return
							}
							s, _, _ = p.step(s, Choice{Actor: i, Variant: v})
						}
					})
				}
				if p.clock {
					r.Delay = func() time.Duration { return m.Delay(s) }
					r.Before = func(c Choice) {
						if c.Actor < 0 {
							s, _, _ = p.step(s, c)
						}
					}
				}
				r.State = func(st *State) { st.Add("state", s) }
				r.Check = func() error { got[s] = true; return nil }
				r.Blocked = func() error { return nil }
			}, o)
			if err != nil || !maps.Equal(got, want) {
				t.Fatalf("seed %d, bounded %v: reached %d of %d states: %v\n%+v", seed, o.PreemptionBound != nil, len(got), len(want), err, p)
			}
		}
	}
}

// laneProgram runs three interchangeable workers. Each takes the steps
// p[0] and p[1], and the shared cell must not reach p[2].
func laneProgram(s *Scenario, p [3]int) {
	slots := make([]int, 3)
	var mu sync.Mutex
	shared := 0
	for id := range 3 {
		s.Go("worker", func(a *Actor) {
			for _, op := range p[:2] {
				switch op {
				case 0:
					a.Step("own")
					slots[id]++
				case 1:
					a.Step("load")
					slots[id] += shared
				case 2:
					a.Step("store")
					shared = slots[id] + 1
				case 3:
					mu.Lock()
					shared += slots[id] + 1
					mu.Unlock()
				case 4:
					slots[id] = shared
					a.Step("pause")
				}
				// An Invariant would rule out partial order with symmetry.
				if shared == p[2] {
					panic("bad")
				}
			}
		})
	}
	Lanes(s, 0, slots)
}

// TestLaneReductions compares the reductions of an interpreted machine with
// plain reachability. The lane walk belongs to the machine and runs only
// with its own checks, so compare whether the search finds a bad state.
func TestLaneReductions(t *testing.T) {
	failing := 0
	for code := range 25 {
		for _, bad := range []int{2, 3, 5} {
			p := [3]int{code / 5, code % 5, bad}
			m, err := CompileCase(p, laneProgram)
			if err != nil {
				t.Fatal(err)
			}
			reached, _, _ := reach(m)
			want := false
			for s := range reached {
				want = want || m.Check(s) != nil
			}
			if want {
				failing++
			}
			for _, o := range []Options{
				{},
				{Symmetry: true},
				{Reduction: ReductionPartialOrder},
				{Reduction: ReductionPartialOrder, Symmetry: true},
				{Reduction: ReductionDPOR, Symmetry: true},
				{Reduction: ReductionEntry},
			} {
				if _, err := m.Explore(o); (err != nil) != want {
					t.Errorf("%v, reduction %d, symmetry %v: want failure %v, got %v", p, o.Reduction, o.Symmetry, want, err)
				}
			}
		}
	}
	if failing == 0 {
		t.Error("no program fails")
	}
}
