package schedtest

import (
	"fmt"
	"go/types"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/loov/schedtest/internal/search"
	"golang.org/x/tools/go/ssa"
)

// initialize gives each machine its own heap, snapshots and register bases.
func (b modelBinding) initialize(reference bool) *image {
	root := b.graph.root
	code := b.graph.program(programKey{blocks: b.blocks, reference: reference, shared: b.shared})
	p := &modelExecution{
		executionConfig: b.executionConfig,
		capturesTest:    len(root.FreeVars) != 0,
		compiledProgram: code,
		list:            code.newFunctions(),
		frameRefs:       make(map[int64][]heapRef),
		objectLayouts:   make(map[int64][]object),
		localLayouts:    make(map[int64][]object),
		continuations:   make(map[int64][]frame),
		actorIDs:        make(map[actorKey]uint32),
		strings:         map[string]int64{},
		tuples:          map[string]int64{},
		values:          [][]int64{nil},
		sentinels:       map[*ssa.Global]int64{},
		implements:      map[implementsKey]bool{},
	}
	p.labels = make(map[int64]string)
	p.layouts = make(map[types.Type]int64)
	p.traceKinds = make(map[*types.TypeName]traceKind)
	p.traceLayouts = make(map[types.Type]traceLayout)
	p.str("")
	if len(p.historyTypes) > 0 && !p.historyLayout(root) {
		panic(limitation(fmt.Sprintf("%s: history layout does not match the test binary", root.Prog.Fset.Position(root.Pos()))))
	}
	s := &image{modelExecution: p, now: 1}
	if reference {
		s.flat = []int64{}
	} else {
		p.initPages()
	}
	s.alloc(1)
	if p.contexts {
		p.contextRoot = s.alloc(1)
		p.contextTail = s.alloc(1)
	}
	if !p.sharedMemory {
		p.directLimit = p.stepLimit
	}
	setup := executor{image: s, t: new(thread), mode: inSetup}
	if p.contexts {
		p.closedDone = setup.channel(0, nil)
		setup.Store(p.closedDone+1, 1)
	}
	if p.panicNil != 0 {
		// panic(nil) creates a zero-sized PanicNilError. The runtime
		// returns the same non-nil pointer on successive panics.
		elem := p.tables[p.panicNil-1].typ.Underlying().(*types.Pointer).Elem()
		addr := setup.allocate(width(elem), elem)
		p.nilPanicValue = -stackBase - p.pack(p.panicNil, addr)
	}
	setup.initGlobals()
	if p.pkgInit != nil {
		setup.push(p.function(p.pkgInit), nil, nil)
		setup.run()
		if s.failure != "" {
			s.raise()
		}
		if len(setup.t.frames) != 0 {
			panic(limitation("package initialization blocked"))
		}
	}
	args := setup.testCaptures(root)
	scenario := s.alloc(1)
	p.runAddr = s.alloc(1)
	setup.Store(scenario, p.runAddr)
	args = append(args, scenario)
	for i, param := range root.Params[1:] {
		if len(p.historyTypes) > 0 && i == 0 {
			setup.historyAddr = setup.allocate(1, types.Typ[types.Int])
			args = append(args, setup.historyAddr)
			continue
		}
		value := setup.input(param.Type(), p.input)
		args = append(args, value)
		if p.invariant != nil {
			p.checks = append(p.checks, p.pack(p.function(p.invariant).id, value))
			pos := p.invariant.Prog.Fset.Position(p.invariant.Pos())
			p.checkSites = append(p.checkSites, fmt.Sprintf("%s:%d", filepath.Base(pos.Filename), pos.Line))
		}
	}
	setup.push(p.function(root), nil, args)
	setup.run()
	if s.failure != "" {
		s.raise()
	}
	if len(s.actors) == 0 {
		panic(search.Misuse("scenario registered no actors"))
	}
	p.fixed, s.objects = slices.Clip(s.objects), nil
	p.distinguishLabels()
	p.retained += bytesOf(p.fixed)
	p.fixedTimers = len(s.timers)
	p.fixedEnd = s.size
	p.typeChecks = setup.findTypeChecks(p.typeInvariants)
	s.initScratch()
	if p.children > 0 {
		s.actors = append(s.actors, make([]thread, p.children)...)
	}
	if p.timed {
		s.actors = append(s.actors, make([]thread, callbackSlots)...)
		if p.dispatchTimers {
			s.actors = append(s.actors, thread{})
		}
		if p.contexts {
			// A deadline has no calling actor to finish propagation.
			s.actors = append(s.actors, thread{})
		}
	}
	if !p.reference {
		p.actorCount = len(s.actors)
	}
	s.expire(0, 0)
	if s.failure != "" {
		s.raise()
	}
	s.checkTypes()
	if err := s.checkError(); err != nil {
		if s.limited {
			panic(limitation("after setup: " + strings.TrimPrefix(s.failure, "model: ")))
		}
		panic("after setup: " + err.Error())
	}
	return s
}

// build wires the selected execution mode into the search machine.
func (b modelBinding) build(mode ModelMode, terminal terminalCheck) search.Machine[ModelState] {
	s := b.initialize(mode != ModelOptimized)
	if mode == ModelCompare {
		peer := b.initialize(false)
		peer.freeze()
		s.peer = peer
		if msg := s.difference(peer); msg != "" {
			panic("reference mismatch after setup: " + msg)
		}
	}
	p := s.modelExecution
	m := search.NewModelMachine(len(s.actors))
	search.Bind(&m).Managed = p

	m.Initial = s.freeze()
	m.Unstarted = func(state ModelState, id int) bool {
		p.mu.Lock()
		defer p.mu.Unlock()
		t := &p.view(state).actors[id]
		return len(t.frames) > 0 && !t.started
	}
	m.Offer = func(state ModelState, id int) (string, int) {
		p.mu.Lock()
		defer p.mu.Unlock()
		return p.view(state).offer(id)
	}
	p.fullCopy = func() search.Machine[ModelState] { return b.build(ModelReference, terminal) }
	peer := s.peer
	m.StorageBytes = func() int64 {
		p.mu.RLock()
		defer p.mu.RUnlock()
		n := p.retained
		if peer != nil {
			n += peer.retained
		}
		return n
	}
	p.snapshotChanges = p.changes
	p.replayHistory = func(events []Event) []WaitEdge { return p.history(events, m.Resume) }
	m.Changes, m.History = p.snapshotChanges, p.replayHistory
	m.Site = func(state ModelState, id int) string {
		p.mu.Lock()
		defer p.mu.Unlock()
		s := p.view(state)
		return s.stack(&s.actors[id])
	}
	var work workspace
	// resume records the step's accesses for sleep sets when rec is set.
	// Each search brings its own record, so concurrent searches cannot
	// read each other's.
	resume := func(state ModelState, c Choice, rec *search.StepRecord) ModelState {
		p.mu.Lock()
		defer p.mu.Unlock()
		src := p.view(state)
		if src.flat == nil && !p.uncached {
			// Keep the successor ready for Check and the next step. A
			// failed fork must not leave the old ID pointing at new data.
			dst := &p.views[p.recent^1]
			dst.valid = false
			n := &dst.image
			work.fork(n, src)
			if c.Actor >= 0 {
				work.restore(&n.actors[c.Actor])
			}
			if rec != nil {
				switch {
				case src.contexts || src.children != 0 || c.Actor < 0:
					rec.Access = search.Access{Unknown: true}
				default:
					rec.Access = src.parkedAccess(&src.actors[c.Actor])
				}
				n.tracking = &rec.Access
				rec.Words.Reads, rec.Words.Writes = rec.Words.Reads[:0], rec.Words.Writes[:0]
				n.exactWords = &rec.Words
			}
			n.stepBase = n.size
			n.advanceWith(c, &work)
			if rec != nil {
				n.tracking, n.exactWords = nil, nil
				// The set is valid until the search's next step.
				w := &rec.Words
				slices.Sort(w.Reads)
				slices.Sort(w.Writes)
				w.Reads, w.Writes = slices.Compact(w.Reads), slices.Compact(w.Writes)
				rec.Access.Exact = w
				if n.failure != "" {
					rec.Access = search.Access{Unknown: true}
				}
			}
			dst.id = n.freeze()
			if rec != nil {
				rec.Moved = n.moved
			}
			dst.valid = true
			p.recent ^= 1
			return dst.id
		}
		n := src.fork(c.Actor)
		n.advance(c)
		if n.peer != nil {
			next := n.peer.fork(c.Actor)
			next.advance(c)
			next.freeze()
			n.peer = next
		}
		return n.freeze()
	}
	m.Resume = func(state ModelState, c Choice) ModelState { return resume(state, c, nil) }
	m.Check = func(state ModelState) error {
		p.mu.Lock()
		defer p.mu.Unlock()
		return p.view(state).checkError()
	}
	if len(p.transitions) != 0 {
		m.CheckTransition = p.checkTransition
	}
	for _, label := range p.goals {
		fn := p.predicates[label]
		search.Bind(&m).Goals = append(search.Bind(&m).Goals, search.NewGoal(label, func(state ModelState) bool { return p.holds(state, fn) }))
	}
	for _, r := range p.responses {
		m.Responses = append(m.Responses, search.Response[ModelState]{r.name, func(s ModelState) bool { return p.holds(s, r.when) }, func(s ModelState) bool { return p.holds(s, r.then) }})
	}
	if p.eventually != 0 {
		m.Eventually = func(state ModelState) bool {
			p.mu.Lock()
			defer p.mu.Unlock()
			return p.view(state).evaluate(p.eventually) != 0
		}
	}
	m.Terminal = func(state ModelState) error {
		p.mu.Lock()
		defer p.mu.Unlock()
		return p.view(state).terminal()
	}
	if p.timed {
		m.Delay = func(state ModelState) time.Duration {
			p.mu.Lock()
			defer p.mu.Unlock()
			return p.view(state).delay()
		}
	}
	if terminal != nil {
		m.Terminal = terminal(m, mode == ModelReference)
	}
	if s.flat == nil && !p.probes && !p.waiters {
		p.reductions(&m)
		built := m
		search.Bind(&m).Built = &built
		p.bindEntry(&m)
	}
	if s.flat == nil && !p.uncached {
		original := m
		search.Bind(&m).RecordResume = func(current search.Machine[ModelState], rec *search.StepRecord) func(ModelState, Choice) ModelState {
			// Recording would bypass a Resume or Access that the caller
			// replaced, and would miss what a replaced Offer reads.
			if !search.Unchanged(&current, &original, search.InRecord) {
				return nil
			}
			return func(state ModelState, c Choice) ModelState { return resume(state, c, rec) }
		}
	}
	return m
}
