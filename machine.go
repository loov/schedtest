package schedtest

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/loov/schedtest/internal/scheduler"
)

// ErrStorageLimit means the machine exceeded Options.MaxBytes.
var ErrStorageLimit = errors.New("schedtest: snapshot storage limit exceeded")

// Access uses one bit per resource to track reads and writes through
// the next scheduling point. Include every variant and any effects on
// other actors' readiness. Set Unknown if the list may be incomplete.
// Set Probe to check both orders with Resume instead. This requires
// side-effect-free transitions, as for DynamicOrder.
type Access = scheduler.Access

// Machine explores schedules by copying Snapshot, which holds the shared state and
// all actor frames. Use only booleans, integers, strings, structs and fixed
// arrays. Offer and Resume must depend only on their arguments.
type Machine[Snapshot comparable] struct {
	native         replayFunc
	symmetryReason string
	project        func(Snapshot) Snapshot
	// CompiledBlocks counts straight-line register blocks linked by the test overlay.
	CompiledBlocks int
	// Eventually must hold at least once on every maximal path.
	Eventually func(Snapshot) bool
	Initial    Snapshot
	Actors     int
	// Offer returns a label and the number of choices. Zero means the
	// actor cannot run in this state.
	Offer func(Snapshot, int) (string, int)
	// Resume returns the state after one chosen operation.
	Resume func(Snapshot, Choice) Snapshot
	// Check runs after every transition, including visits to known states.
	Check func(Snapshot) error
	// Terminal checks for deadlock when no actor can run.
	Terminal func(Snapshot) error
	// Delay offers a positive clock advance after the actor choices.
	Delay func(Snapshot) time.Duration
	// ClockAccess covers the deadline guard and effects of a clock jump.
	// It is required for access-based reductions on timed machines.
	ClockAccess func(Snapshot) Access
	// Site locates a step in the source for failure reports.
	Site func(Snapshot, int) string
	// StorageBytes estimates the retained snapshot payload in bytes.
	StorageBytes func() int64
	// Changes describes a transition for a diagnostic replay of opaque states.
	Changes func(Snapshot, Snapshot) []Change
	// History annotates the final failure replay with synchronization events.
	History func([]Event) []WaitEdge
	// Canonical maps symmetric states to a common key, preserving behavior.
	Canonical func(Snapshot) Snapshot
	// Unstarted reports whether the actor is still at its initial entry.
	// Once false it must remain false along that path.
	Unstarted func(Snapshot, int) bool
	exchange  []actorRange
	// Representative selects one actor per equivalent group.
	Representative func(Snapshot, int) bool
	// Access must include everything through the next gate. Independent
	// actions must commute and preserve each other's enabled choices.
	Access        func(Snapshot, int) Access
	Mutation      *Mutation[Snapshot] // optional generated in-place transitions
	bound         *boundObservers[Snapshot]
	seenOnResume  func(Snapshot) bool
	stateID       func(Snapshot) uint32
	instance      uint64 // distinguishes machines whose state IDs are local
	walkFactory   func(Machine[Snapshot]) Machine[Snapshot]
	startTogether func() bool
	startConflict func() bool
	forkWalk      func(Snapshot) Machine[Snapshot]
	leave         func(Snapshot)
	storage       func() (int64, int64, int64)
}

// Search explores m and fails t on the first error. By default it copies
// the state at each branch and skips states that compare equal. Steps
// counts transitions, so a shared prefix counts only once.
func (m Machine[Snapshot]) Search(t testing.TB, opts Options) Stats {
	t.Helper()
	opts.commandOptions(false)
	if opts.Auto {
		t.Log("schedtest:", m.Explain(opts))
	}
	stats, err := m.search(opts)
	reportRun(t, opts, stats, err)
	if err != nil {
		t.Fatal(err)
	}
	return stats
}

type traversal[S comparable] struct {
	deadline time.Time
	pool     *pool
	machine  Machine[S]
	views    Observers[S]
	opts     Options
	stats    Stats
	seen     map[S]struct{}
	ids      stateIDs
	sleeps   map[S]uint64
	path     []Choice
	tracing  bool
}

func (m Machine[Snapshot]) search(opts Options) (Stats, error) { return m.Explore(opts) }

// Explore runs the machine without a testing handle. Use errors.As to
// extract a *Failure when a schedule fails. Invalid options can produce
// an error before the search starts.
func (m Machine[Snapshot]) Explore(opts Options) (Stats, error) {
	if opts.Graph != nil && (opts.Iterative || opts.Verify || opts.Checkpoint != nil) {
		return Stats{}, fmt.Errorf("schedtest: graph recording requires a single traversal")
	}
	if opts.Iterative {
		return opts.iterate(m.Explore)
	}
	if opts.Auto {
		m.selectMode(&opts)
	}
	if m.Actors < 0 || m.Offer == nil || m.Resume == nil {
		return Stats{}, fmt.Errorf("schedtest: invalid machine")
	}
	if err := checkValue(reflect.TypeFor[Snapshot]()); err != nil {
		return Stats{}, err
	}
	if opts.DPOR && (m.Access == nil || m.Actors > 64 || m.Delay != nil && (m.ClockAccess == nil || m.Actors == 64) || m.Eventually != nil || opts.Workers > 1 || opts.Exhaustive || opts.PartialOrder || opts.DynamicOrder || opts.Compact || opts.policy()) {
		return Stats{}, fmt.Errorf("schedtest: DPOR requires serial safety exploration, access sets for all choices, at most 64 actors including the clock and only optional symmetry")
	}
	if opts.DynamicOrder && (m.Actors > 64 || opts.Exhaustive || opts.Symmetry || opts.PartialOrder || opts.Compact || m.Eventually != nil || opts.policy()) {
		return Stats{}, fmt.Errorf("schedtest: dynamic order requires at most 64 actors and an unbounded value safety search without other reductions")
	}
	together := opts.PartialOrder && opts.Symmetry
	if together && (opts.Workers > 1 || opts.Verify || opts.Trace != nil || opts.Graph != nil || opts.budgeted() || opts.MaxRuns != 0 || opts.Schedule != "" || opts.Compact || m.walkFactory == nil) {
		return Stats{}, fmt.Errorf("schedtest: partial order with symmetry requires an unlimited serial lane search")
	}
	if opts.PartialOrder && !together && (m.Access == nil || m.Actors > 64 || opts.Exhaustive || (m.Delay != nil && m.ClockAccess == nil)) {
		return Stats{}, fmt.Errorf("schedtest: partial order requires access information for actors and any clock, at most 64 actors and no other reduction")
	}
	if opts.Symmetry && (m.Canonical == nil || opts.Exhaustive) {
		if m.Canonical == nil && m.symmetryReason != "" {
			return Stats{}, fmt.Errorf("schedtest: symmetry unavailable: %s", m.symmetryReason)
		}
		return Stats{}, fmt.Errorf("schedtest: symmetry requires a canonical key and state merging")
	}
	if opts.MaxSteps <= 0 {
		opts.MaxSteps = 1000
	}
	if opts.Compact && (m.Mutation == nil || opts.Workers > 1 || opts.PartialOrder || opts.Exhaustive) {
		return Stats{}, fmt.Errorf("schedtest: compact search requires a serial mutation plan with state merging and no partial order")
	}
	if opts.Audit && !opts.Compact {
		return Stats{}, fmt.Errorf("schedtest: value audit requires compact mode")
	}
	if m.Eventually != nil && (opts.Symmetry || opts.PartialOrder || opts.Verify || opts.Compact || opts.Exhaustive) {
		return Stats{}, fmt.Errorf("schedtest: progress requires the full value graph")
	}
	if opts.WeakFair && m.Eventually == nil {
		return Stats{}, fmt.Errorf("schedtest: weak fairness requires Eventually")
	}
	deadline, err := opts.deadline()
	if err != nil {
		return Stats{}, err
	}
	if opts.policy() && (opts.Compact || opts.Symmetry || opts.PartialOrder) || opts.budgeted() && (opts.Verify || opts.Workers > 1 || m.Eventually != nil) {
		return Stats{}, fmt.Errorf("schedtest: budgeted value search requires serial safety exploration without reductions")
	}
	replay := m
	if opts.Symmetry && !opts.DPOR && !opts.Verify && opts.Graph == nil && opts.Schedule == "" && !opts.Compact && m.walkFactory != nil {
		m = m.walkFactory(m)
	}
	if together {
		opts.PartialOrder = false
		if m.startTogether == nil || !m.startTogether() {
			return Stats{}, fmt.Errorf("schedtest: partial order with symmetry requires cacheable lane steps")
		}
	}
	if opts.Storage != nil && m.StorageBytes != nil {
		defer func() {
			if together && m.startConflict() {
				return
			}
			if m.storage != nil {
				program, visited, cache := m.storage()
				opts.Storage(StorageStats{program, visited, cache})
			} else {
				opts.Storage(StorageStats{Snapshots: m.StorageBytes()})
			}
		}()
	}
	if opts.MaxBytes != 0 {
		if opts.MaxBytes < 0 || m.StorageBytes == nil || opts.Compact || opts.Verify || opts.Workers > 1 || m.Eventually != nil {
			return Stats{}, fmt.Errorf("schedtest: MaxBytes requires a positive limit and a serial safety machine with storage accounting")
		}
		used := m.StorageBytes
		if used() > opts.MaxBytes {
			return Stats{}, ErrStorageLimit
		}
		check := m.Check
		m.Check = func(s Snapshot) error {
			if check != nil {
				if err := check(s); err != nil {
					return err
				}
			}
			if used() > opts.MaxBytes {
				return ErrStorageLimit
			}
			return nil
		}
	}
	if opts.Verify {
		return m.verify(opts)
	}
	x := traversal[Snapshot]{deadline: deadline, machine: m, opts: opts, seen: make(map[Snapshot]struct{})}
	if opts.PartialOrder || opts.DynamicOrder {
		x.sleeps = make(map[Snapshot]uint64, opts.ExpectedStates)
	} else if m.stateID != nil && m.seenOnResume == nil && !opts.Exhaustive {
		x.ids.pages = make(map[uint32]*idPage)
	} else if opts.ExpectedStates > 0 && !opts.Compact && m.seenOnResume == nil {
		x.seen = make(map[Snapshot]struct{}, opts.ExpectedStates)
	}
	if opts.Graph != nil {
		if opts.Graph.Limit < 0 || opts.Workers > 1 || opts.Compact || opts.PartialOrder || opts.DynamicOrder || m.Eventually != nil {
			return Stats{}, fmt.Errorf("schedtest: graph recording requires a serial safety search without speculative steps")
		}
		x.machine = recordGraph(m, opts.Graph)
	}
	route, err := parseSchedule(opts.Schedule)
	if err != nil {
		return Stats{}, err
	}
	if route == nil && m.Eventually != nil && opts.MaxRuns > 0 {
		return Stats{}, fmt.Errorf("schedtest: progress requires an unlimited path count")
	}
	if route != nil {
		// A fair cycle may span several shorter cycles. Replay the
		// full witness even if it exceeds the search depth limit.
		if len(route) > opts.MaxSteps && m.Eventually == nil {
			return Stats{}, fmt.Errorf("path longer than %d steps", opts.MaxSteps)
		}
		err = x.machine.follow(route, &x.stats, &x.path, nil)
		if err == nil && m.Eventually != nil {
			err = m.progressReplay(x.path, opts.WeakFair)
		}
		x.finish()
	} else if opts.DPOR {
		err = x.dpor()
	} else if opts.policy() {
		err = x.budget(deadline)
	} else if opts.Compact {
		err = x.compact()
	} else if opts.Workers > 1 && opts.MaxRuns <= 0 {
		err = x.parallel()
	} else {
		err = x.walk()
	}
	if together && m.startConflict() {
		// Discard the speculative walk and its visited keys. The ordinary
		// symmetry search explores every ordering of actor registration.
		return replay.Explore(opts)
	}
	if err == nil && x.stats.Complete && m.Eventually != nil {
		x.path, err = m.progress(opts)
		if err != nil {
			x.stats.Complete = false
		}
	}
	x.stats.States += len(x.seen) + len(x.sleeps)
	if opts.MaxBytes > 0 && (err == ErrStorageLimit || err == nil && m.StorageBytes() > opts.MaxBytes) {
		x.stats.Complete = false
		return x.stats, ErrStorageLimit
	}
	if err != nil {
		if route == nil && !x.tracing {
			x.finish()
		}
		f := &Failure{Run: x.stats.Runs, Cause: err, Path: x.path, requested: route}
		if opts.Graph != nil {
			opts.Graph.highlight(x.path)
			g := *opts.Graph
			f.Graph = &g
		}
		replay.diagnose(f, route == nil || minimizing())
		return x.stats, f
	}
	return x.stats, nil
}

func (x *traversal[S]) walk() (err error) {
	defer catchPanic(&err)
	x.stats.Complete, err = x.visit(x.machine.Initial, 0)
	return err
}

func (x *traversal[S]) finish() {
	x.stats.Runs++
	if x.opts.Trace != nil {
		x.tracing = true
		x.opts.Trace(slices.Clone(x.path))
		x.tracing = false
	}
}

// Leave the failing path intact for diagnostics. Returning false without
// an error means another branch exists beyond the caller's run limit.
func (x *traversal[S]) visit(state S, sleep uint64) (bool, error) {
	leaf := true
	for actor := 0; actor <= x.machine.Actors; actor++ {
		var c Choice
		var count int
		if actor == x.machine.Actors {
			if x.machine.Delay == nil {
				break
			}
			d := x.machine.Delay(state)
			if d <= 0 {
				break
			}
			c = Choice{Actor: -1, Delay: d}
			count = 1
		} else {
			if x.opts.Symmetry && x.machine.Representative != nil && !x.machine.Representative(state, actor) {
				continue
			}
			c.Actor = actor
			c.Label, count = x.machine.Offer(state, actor)
		}
		if count < 0 {
			return false, fmt.Errorf("negative variant count for actor %d", actor)
		}
		if count == 0 {
			continue
		}
		leaf = false
		if sleep&(1<<actor) != 0 {
			continue
		}
		var independent, probe uint64
		if x.opts.PartialOrder && c.Actor >= 0 {
			independent, probe = scheduler.Sleep(state, actor, sleep, x.machine.Access)
		} else if x.opts.DynamicOrder && actor >= 0 {
			probe = sleep
		}
		if x.opts.DynamicOrder || x.opts.PartialOrder {
			sleep |= 1 << actor
		}
		for v := range count {
			if x.pool != nil && x.pool.stopped.Load() {
				return false, nil
			}
			if x.expired() || x.opts.MaxRuns > 0 && x.stats.Runs >= x.opts.MaxRuns {
				return false, nil
			}
			if len(x.path) >= x.opts.MaxSteps {
				return false, fmt.Errorf("path longer than %d steps", x.opts.MaxSteps)
			}
			c.Variant = v
			x.path = append(x.path, c)
			x.stats.Steps++
			next := x.machine.Resume(state, c)
			if check := x.machine.Check; check != nil {
				if err := check(next); err != nil {
					return false, err
				}
			}
			// A clock advance can enable several callbacks. Explore it
			// after every prefix and wake all sleeping alternatives.
			child := independent
			if probe != 0 {
				child |= x.machine.dynamicSleep(state, next, c, probe)
			}
			key := next
			var known bool
			pending := child
			if seen := x.machine.seenOnResume; seen != nil {
				known = seen(next)
				if !known {
					x.stats.States++
				}
			} else {
				if x.opts.Symmetry {
					key = x.machine.Canonical(next)
				}
				pending, known = x.claim(key, child)
			}
			if known {
				x.finish()
			} else if x.pool == nil || !x.fork(next, pending) {
				if complete, err := x.visit(next, pending); !complete || err != nil {
					return false, err
				}
			}
			if !known && x.machine.leave != nil {
				x.machine.leave(next)
			}
			x.path = x.path[:len(x.path)-1]
		}
	}
	if leaf {
		if x.machine.Terminal != nil {
			if err := x.machine.Terminal(state); err != nil {
				return false, err
			}
		}
		x.finish()
	}
	return true, nil
}

// Comparable pointers and interfaces can share mutable data between
// branches. Reject them before copying the first snapshot.
func checkValue(t reflect.Type) error {
	switch t.Kind() {
	case reflect.Bool, reflect.String, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64, reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
	case reflect.Array:
		return checkValue(t.Elem())
	case reflect.Struct:
		for f := range t.Fields() {
			f := f
			if err := checkValue(f.Type); err != nil {
				return fmt.Errorf("%s: %w", f.Name, err)
			}
		}
	default:
		return fmt.Errorf("schedtest: unsupported snapshot type %s", t)
	}
	return nil
}

func (x *traversal[S]) claim(key S, child uint64) (uint64, bool) {
	if x.ids.pages != nil {
		known := x.ids.mark(x.machine.stateID(key), x.pool)
		if !known {
			x.stats.States++
		}
		return 0, known
	}
	if x.pool != nil {
		x.pool.visited.Lock()
		defer x.pool.visited.Unlock()
	}
	if x.opts.PartialOrder || x.opts.DynamicOrder {
		// An earlier visit may have skipped an actor that can now
		// run. Skip only actors that slept on both visits.
		prior, known := x.sleeps[key]
		if known {
			child &= prior
			if child == prior {
				return child, true
			}
		}
		x.sleeps[key] = child
		return child, false
	}
	_, known := x.seen[key]
	if !known {
		x.seen[key] = struct{}{}
	}
	return 0, known && !x.opts.Exhaustive
}
