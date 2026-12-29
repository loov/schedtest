package schedtest

import (
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"strings"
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
	wide   bool // opPick chooses among all three cells
	equal  int  // the first actor whose steps all later actors share
	fault  randomFault
}

// randomFault makes one callback fail in one state and its permutations.
type randomFault struct {
	kind  faultKind
	state randomState // canonical
}

type faultKind uint8

const (
	noFault faultKind = iota
	checkFault
	checkPanic
	terminalFault
	terminalPanic
	offerPanic
	negativeOffer
	delayPanic
	faultKinds
)

// fails reports whether the callback for kind fails in s.
func (p *randomProgram) fails(kind faultKind, s randomState) bool {
	return p.fault.kind == kind && p.canonical(s) == p.fault.state
}

// canonical sorts the actors that share their steps.
func (p *randomProgram) canonical(s randomState) randomState {
	slices.Sort(s.PC[p.equal:])
	return s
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
	p.wide = rng.IntN(4) == 0
	return p
}

func (p *randomProgram) offer(s randomState, i int) (string, int) {
	if i == 2 && p.fails(offerPanic, s) {
		panic("bad offer")
	}
	if i == 2 && p.fails(negativeOffer, s) {
		return "", -1
	}
	if int(s.PC[i]) == len(p.ops[i]) {
		return "", 0
	}
	switch op := p.ops[i][s.PC[i]]; {
	case op.kind == opTake && s.Data[op.r] == 0, op.kind == opLock && s.Data[op.r] != 0:
		return "", 0
	case op.kind == opPick && p.wide:
		return "pick", 3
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
			for v := range 3 {
				if _, n := p.offer(s, i); op.kind == opPick && v >= n {
					break
				}
				// Steps with fewer variants ignore the rest.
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
	m.Check = func(s randomState) error {
		if p.fails(checkPanic, s) {
			panic("bad check")
		}
		if p.fails(checkFault, s) {
			return Violation("bad")
		}
		return nil
	}
	m.Terminal = func(s randomState) error {
		if p.fails(terminalPanic, s) {
			panic("bad terminal")
		}
		if p.fails(terminalFault, s) {
			return Violation("bad")
		}
		return nil
	}
	if p.clock || p.fault.kind == delayPanic {
		// Actor 0 starts the clock, and stops it by starting over.
		m.Delay = func(s randomState) time.Duration {
			if p.fails(delayPanic, s) {
				panic("bad delay")
			}
			if p.clock && s.PC[0] > 0 && s.T < 2 {
				return 1
			}
			return 0
		}
		m.ClockAccess = func(randomState) Access { return Access{Unknown: true} }
	}
	// The clock depends on actor 0, so it cannot swap with others.
	if p.equal < 2 && !(p.equal == 0 && p.clock) {
		m.Canonical = p.canonical
	}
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
	m.recordResume = func(_ Machine[randomState], rec *stepRecord) func(randomState, Choice) randomState {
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
	var mu sync.Mutex
	m.stateID = func(s randomState) uint32 {
		mu.Lock()
		defer mu.Unlock()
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
// search engine. It also lists the reached states in the order it found them.
func reach[S comparable](m Machine[S]) (reached, terminal map[S]bool, order []S) {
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
					reached[next] = true
					order = append(order, next)
					queue = append(queue, next)
				}
			}
		}
	}
	return reached, terminal, order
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
	for err == nil && o.Checkpoint != nil && !o.Checkpoint.Done() {
		// Continue from saved data, as another process does.
		data, err := o.Checkpoint.MarshalBinary()
		if err != nil {
			return nil, nil, err
		}
		o.Checkpoint = &Checkpoint{ID: o.Checkpoint.ID}
		if err := o.Checkpoint.UnmarshalBinary(data); err != nil {
			return nil, nil, err
		}
		if st, err = m.Explore(o); err != nil {
			return nil, nil, err
		}
	}
	if err == nil && !st.Complete && o.PreemptionBound == nil {
		err = fmt.Errorf("incomplete: %+v", st)
	}
	return reached, terminal, err
}

// randomMode is one way to search a random program.
type randomMode struct {
	name string
	m    Machine[randomState]
	o    Options
}

// inChunks makes a search stop and resume after a few paths.
func inChunks(o Options, runs int) Options {
	o.Checkpoint, o.MaxRuns = &Checkpoint{ID: "random"}, runs
	return o
}

// modes lists searches that must agree with plain reachability. The
// reductions run on every program, and all adds the modes that share more of
// their code. The coverage goal is the last of the given states.
func (p *randomProgram) modes(order []randomState, all bool) []randomMode {
	m := p.machine()
	modes := []randomMode{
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
		runs, last := 1+len(order)/4, m.Initial
		if len(order) > 0 {
			last = order[len(order)-1]
		}
		modes = append(modes, []randomMode{
			{"chunks", m, inChunks(Options{}, runs)},
			{"seeded chunks", m, inChunks(Options{Seed: 3, Coverage: true}, runs)},
			{"compact", m, Options{Compact: true}},
			{"compact with symmetry", m, Options{Compact: true, Symmetry: true}},
			{"parallel", m, Options{Workers: 3}},
			{"parallel with IDs", withStateIDs(m), Options{Workers: 3}},
			{"parallel dynamic order", m, Options{Reduction: ReductionDynamicOrder, Workers: 3}},
			{"parallel symmetry", m, Options{Symmetry: true, Workers: 3}},
			{"partial order with budgets", m, Options{Reduction: ReductionPartialOrder, TimeLimit: time.Hour, MaxRuns: 1 << 30}},
			{"DPOR with budgets", m, Options{Reduction: ReductionDPOR, TimeLimit: time.Hour, MaxRuns: 1 << 30}},
			{"goal", withGoal(m, last), Options{}},
			{"goal in chunks", withGoal(m, last), inChunks(Options{}, runs)},
			{"goal under partial order", withGoal(m, last), Options{Reduction: ReductionPartialOrder}},
			{"goal under DPOR", withGoal(m, last), Options{Reduction: ReductionDPOR}},
		}...)
	}
	if m.Canonical == nil {
		modes = slices.DeleteFunc(modes, func(mode randomMode) bool { return mode.o.Symmetry })
	}
	return modes
}

// check compares search modes with plain reachability.
func (p *randomProgram) check(all bool) error {
	m := p.machine()
	reached, terminal, order := reach(m)
	canonical := func(set map[randomState]bool) map[randomState]bool {
		out := map[randomState]bool{}
		for s := range set {
			out[m.Canonical(s)] = true
		}
		return out
	}
	for _, mode := range p.modes(order, all) {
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
			"chunks":    inChunks(Options{PreemptionBound: &bound}, 1+len(reached)/4),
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

// failing returns the programs that p becomes when one callback fails in a
// state it reaches, one for each callback.
func (p randomProgram) failing(seed uint64) []*randomProgram {
	_, terminal, order := reach(p.machine())
	rng := rand.New(rand.NewPCG(seed, 2))
	var ends []randomState
	for _, s := range order {
		if terminal[s] {
			ends = append(ends, s)
		}
	}
	var out []*randomProgram
	for kind := noFault + 1; kind < faultKinds; kind++ {
		from := order
		if kind == terminalFault || kind == terminalPanic {
			from = ends
		}
		if len(from) == 0 {
			continue
		}
		q := p
		q.fault = randomFault{kind, p.canonical(from[rng.IntN(len(from))])}
		out = append(out, &q)
	}
	return out
}

// search runs a mode to its end, resuming its checkpoint.
func (mode randomMode) search() error {
	// A site makes Explore minimize and replay the failure.
	mode.m.Site = func(randomState, int) string { return "site" }
	_, err := mode.m.Explore(mode.o)
	for err == nil && mode.o.Checkpoint != nil && !mode.o.Checkpoint.Done() {
		_, err = mode.m.Explore(mode.o)
	}
	return err
}

// checkFailure expects every mode to find the fault of p.
func (p *randomProgram) checkFailure(order []randomState, all bool) error {
	for _, mode := range p.modes(order, all) {
		err := mode.search()
		if err == nil && mode.o.Reduction == ReductionDPOR && p.fault.kind != terminalFault && p.fault.kind != terminalPanic {
			continue // DPOR may skip intermediate states
		}
		if err := p.checkReplay(err, 0); err != nil {
			return fmt.Errorf("%s: %w\n%+v", mode.name, err, *p)
		}
	}
	return nil
}

// checkReplay expects a failure whose schedules fail in the same way in a
// search without reductions.
func (p *randomProgram) checkReplay(err error, limit int) error {
	f, ok := err.(*Failure)
	if !ok {
		return fmt.Errorf("expected a failure, got %w", err)
	}
	if strings.Contains(f.Details, "did not reproduce") {
		return err
	}
	for _, path := range [][]Choice{f.Path, f.Reproducer()} {
		_, again := p.machine().Explore(Options{Schedule: Schedule(path), MaxSteps: limit})
		if g, ok := again.(*Failure); !ok || failureSignature(g.Cause) != failureSignature(f.Cause) {
			return fmt.Errorf("replay of %q ended with %v, want %w", Schedule(path), again, err)
		}
	}
	return nil
}

// checkVerify expects verification to accept the reductions of p, which are
// all correct.
func (p *randomProgram) checkVerify(limit int) error {
	m := p.machine()
	reductions := []Options{{}, {Compact: true}, {Reduction: ReductionPartialOrder}, {Reduction: ReductionDynamicOrder}, {Reduction: ReductionDPOR}}
	if m.Canonical != nil {
		reductions = append(reductions, Options{Symmetry: true}, Options{Reduction: ReductionDPOR, Symmetry: true})
	}
	for _, o := range reductions {
		if o.Reduction == ReductionDPOR && p.fault.kind != noFault && p.fault.kind != terminalFault && p.fault.kind != terminalPanic {
			continue // Access does not cover the reads of these callbacks
		}
		o.Verify, o.MaxSteps = true, limit
		_, err := m.Explore(o)
		if err == nil && p.fault.kind == noFault || err != nil && strings.Contains(err.Error(), "raise MaxSteps") {
			continue
		}
		if err := p.checkReplay(err, limit); err != nil {
			return fmt.Errorf("verify, compact %v, reduction %d, symmetry %v: %w\n%+v", o.Compact, o.Reduction, o.Symmetry, err, *p)
		}
	}
	return nil
}

// TestRandomFailures makes one callback of a random program fail in a random
// state. Every search has to find it, on a path that replays.
func TestRandomFailures(t *testing.T) {
	seeds := uint64(80)
	if testing.Short() {
		seeds = 20
	}
	for seed := range seeds {
		p := newRandomProgram(seed)
		_, _, order := reach(p.machine())
		if len(order) == 0 {
			continue
		}
		for _, q := range p.failing(seed) {
			err := q.checkFailure(order, seed%10 == 0)
			if err == nil && p.loops == [3]bool{} {
				err = q.checkVerify(0)
			}
			if err != nil {
				t.Errorf("seed %d: %v", seed, err)
			}
		}
	}
}

// TestRandomStepLimit gives random programs too few steps. A search can
// still pass by merging a long path into a known state. A failure has to
// replay, and verification must not blame a correct reduction.
func TestRandomStepLimit(t *testing.T) {
	for seed := range uint64(201) {
		if seed == 200 {
			seed = 693 // only the reference search exceeds a limit of 6
		}
		p := newRandomProgram(seed)
		_, _, order := reach(p.machine())
		if len(order) == 0 {
			continue
		}
		limit := 1 + int(seed%7)
		for _, mode := range p.modes(order, seed%10 == 0) {
			mode.o.MaxSteps = limit
			if err := mode.search(); err == nil {
				continue
			} else if err := p.checkReplay(err, limit); err != nil {
				t.Errorf("seed %d, %s: %v\n%+v", seed, mode.name, err, p)
			}
		}
		if p.loops == [3]bool{} {
			for limit := range 9 {
				if err := p.checkVerify(1 + limit); err != nil {
					t.Errorf("seed %d, limit %d: %v", seed, 1+limit, err)
				}
			}
		}
	}
}

// TestRandomWrongReductions verifies mutations that jump to a state where
// the check fails. The failure looks like the real one, so verification has
// to follow the path.
func TestRandomWrongReductions(t *testing.T) {
	blamed := 0
	for seed := range uint64(200) {
		p := newRandomProgram(seed)
		if p.loops != [3]bool{} {
			continue
		}
		for _, q := range p.failing(seed) {
			if q.fault.kind != checkFault && q.fault.kind != checkPanic {
				continue
			}
			m := q.machine()
			m.Mutation.Access = func(*randomState, int) Access { return Access{Unknown: true} }
			m.Mutation.Apply = func(s *randomState, c Choice) {
				if *s = m.Resume(*s, c); c.Actor == 2 {
					*s = q.fault.state
				}
			}
			_, err := m.Explore(Options{Compact: true, Verify: true})
			switch err.(type) {
			case *verificationError, *planError:
				blamed++
			case *Failure:
				if err := q.checkReplay(err, 0); err != nil {
					t.Errorf("seed %d: accepted a wrong reduction: %v\n%+v", seed, err, *q)
				}
			default:
				t.Fatalf("seed %d: want a reduction error or a reproducible failure, got %v", seed, err)
			}
		}
	}
	if blamed == 0 {
		t.Error("no wrong reduction was blamed")
	}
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

// native runs p as goroutines and passes each reached state to check.
func (p *randomProgram) native(check func(randomState) error) func(*NativeRun) {
	m := p.machine()
	return func(r *NativeRun) {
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
		if m.Delay != nil {
			r.Delay = func() time.Duration { return m.Delay(s) }
			r.Before = func(c Choice) {
				if c.Actor < 0 {
					s, _, _ = p.step(s, c)
				}
			}
		}
		r.State = func(st *State) { st.Add("state", s) }
		r.Check = func() error { return check(s) }
		r.Blocked = func() error { return nil }
	}
}

// TestRandomNative compares the states the native runner reaches with the
// value search, with and without a preemption bound, and replays failures.
func TestRandomNative(t *testing.T) {
	failures := 0
	for seed := range uint64(100) {
		p := newRandomProgram(seed)
		if p.clock && seed >= 20 {
			continue // clocks add many paths, and each one replays
		}
		modes := []Options{{}, {PreemptionBound: new(0)}, {PreemptionBound: new(1)}}
		if seed%4 == 0 {
			modes = append(modes, Options{Exact: true}, Options{Seed: 3}, Options{Coverage: true}, Options{PreemptionBound: new(1), Iterative: true})
		}
		for _, o := range modes {
			want, _, err := explored(p.machine(), Options{PreemptionBound: o.PreemptionBound})
			if err != nil {
				t.Fatal(err)
			}
			got := map[randomState]bool{}
			_, err = search(t, p.native(func(s randomState) error { got[s] = true; return nil }), o)
			if err != nil || !maps.Equal(got, want) {
				t.Fatalf("seed %d, bounded %v, iterative %v, exact %v, seeded %v, coverage %v: reached %d of %d states: %v\n%+v",
					seed, o.PreemptionBound != nil, o.Iterative, o.Exact, o.Seed != 0, o.Coverage, len(got), len(want), err, p)
			}
		}
		if seed%4 != 0 {
			continue
		}
		for _, q := range p.failing(seed) {
			if q.fault.kind == terminalFault || q.fault.kind == terminalPanic {
				continue // a native path that ends has nothing left to check
			}
			setup := q.native(q.machine().Check)
			_, err := runScenario(t, setup, Options{})
			if err == nil && (q.fault.kind == offerPanic || q.fault.kind == negativeOffer) {
				continue // the native runner does not ask an actor that returned
			}
			failures++
			f, ok := err.(*Failure)
			if !ok {
				t.Fatalf("seed %d: missed a failure: %v\n%+v", seed, err, *q)
			}
			for _, path := range [][]Choice{f.Path, f.Reproducer()} {
				_, again := runScenario(t, setup, Options{Schedule: Schedule(path)})
				if g, ok := again.(*Failure); !ok || failureSignature(g.Cause) != failureSignature(f.Cause) {
					t.Errorf("seed %d: replay of %q ended with %v, want %v\n%+v", seed, Schedule(path), again, err, *q)
				}
			}
		}
	}
	if failures == 0 {
		t.Error("no program failed")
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
// with its own checks, so compare whether the search finds a bad state. Every
// reduction also has to save steps somewhere, or the test would pass even if
// all of them fell back to a plain search.
func TestLaneReductions(t *testing.T) {
	modes := []struct {
		o    Options
		over int // the mode with one reduction less
	}{
		{Options{}, 0},
		{Options{Symmetry: true}, 0},
		{Options{Reduction: ReductionPartialOrder}, 0},
		{Options{Reduction: ReductionPartialOrder, Symmetry: true}, 1},
		{Options{Reduction: ReductionDPOR, Symmetry: true}, 0},
		{Options{Reduction: ReductionEntry}, 0},
	}
	saves := make([]bool, len(modes))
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
			steps := make([]int, len(modes))
			for i, mode := range modes {
				st, err := m.Explore(mode.o)
				if (err != nil) != want {
					t.Errorf("%v, reduction %d, symmetry %v: want failure %v, got %v", p, mode.o.Reduction, mode.o.Symmetry, want, err)
				}
				steps[i] = st.Steps
				saves[i] = saves[i] || !want && steps[i] < steps[mode.over]
			}
		}
	}
	if failing == 0 {
		t.Error("no program fails")
	}
	for i, mode := range modes[1:] {
		if !saves[i+1] {
			t.Errorf("reduction %d, symmetry %v never saves a step", mode.o.Reduction, mode.o.Symmetry)
		}
	}
}
