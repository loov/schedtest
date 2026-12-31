//go:build crosscheck

package schedtest

import (
	"bytes"
	"cmp"
	"encoding/gob"
	"errors"
	"fmt"
	"reflect"
	"runtime"
	"slices"
	"sync"

	"github.com/loov/schedtest/internal/command"
	"github.com/loov/schedtest/internal/search"
	"github.com/loov/schedtest/internal/statekey"
	"github.com/loov/schedtest/internal/symcheck"
)

// With the tag crosscheck, compiling a scenario also searches it with every
// reduction, with two workers and with SharedMemory. Each of them has to
// agree with the plain search. If one does not, the compile returns an error
// and the test that owns the scenario fails. The tests then cover the
// combinations of modes that nobody wrote a test for:
//
//	go test -tags crosscheck . ./internal/modeltest ./examples/...
//
// It takes too long for every run. Use it after a change to locks, waits,
// timers, shared memory or a reduction.
func crossCheck() modeCheck { return crossOptions{}.checkModes }

// Private compiler tests can request one path per mode, exercise a path
// longer than the default budget, or declare an invalid actor swap.
type crossOptions struct {
	probe        bool
	maxSteps     int
	rejectedSwap *int
}

const (
	// crossRuns bounds the paths of the plain search. Larger graphs
	// get bounded probes of the other modes.
	crossRuns = 5000
	// crossVerify and crossSteps bound the paths of an unmerged search and
	// their length. Verify repeats that search for each mode.
	crossVerify = 200
	crossSteps  = 100
)

// expectedCrossFailure lists known differences between a plain search
// and one with SharedMemory. Use the complete runtime symbol of the
// fixture, the mode that failed and the cause of the failing path.
// Reports also contain source text and diagnostics from other calls.
func expectedCrossFailure(symbol string, overlay bool, model *modelExecution, plain, shared error) bool {
	const (
		examples = "github.com/loov/schedtest/examples/"
		fixtures = "github.com/loov/schedtest/internal/compilertest/"
		tests    = "github.com/loov/schedtest/internal/modeltest"
		batch    = "github.com/loov/schedtest/internal/compiler/testdata/boundary/batch"
	)
	if plain != nil {
		f, ok := plain.(*Failure) //nolint:errorlint // Only a failure reported by this search counts.
		if shared != nil || overlay || !ok || f == nil {
			return false
		}
		if _, limited := f.Cause.(Limitation); !limited { //nolint:errorlint // Only the direct cause counts.
			return false
		}
		switch symbol {
		case tests + ".TestRecoveredRuntimeErrorLoop.func1":
			// In the plain run the loop has no scheduling point. Shared
			// loads add one.
			return len(f.Path) == 1 && f.Path[0] == (Choice{Label: "actor0"})
		case fixtures + "boundary.frameRecovery":
			// Shared accesses split the step that recovers a nil index
			// and increments the counter in the budget sweep.
			return model != nil && model.stepLimit > 0 && model.stepLimit < instructionLimit &&
				slices.Equal(f.Path, []Choice{{Label: "recover"}, {Label: "loop"}})
		case fixtures + "dynamic.exercise":
			// TestDynamic lowers the instruction budget. Shared accesses
			// split the step that unwinds the recursive calls after leaf.
			return model != nil && model.stepLimit > 0 && model.stepLimit < instructionLimit &&
				slices.Equal(f.Path, []Choice{{Label: "actor"}, {Label: "receiver"}, {Label: "leaf"}})
		}
		return false
	}
	f, ok := shared.(*Failure) //nolint:errorlint // Only a failure reported by this search counts.
	if !ok || f == nil {
		return false
	}
	site, violation := f.Cause.(Violation)    //nolint:errorlint // A wrapped violation can be the payload of a panic.
	p, escaped := f.Cause.(search.ModelPanic) //nolint:errorlint // Distinguish escaping panics from other faults.
	stringPanic := escaped && p.Type == "string"
	if overlay {
		// In the generated snapshot fixtures, a peer can change a
		// contract input between loads or hold a lock when Can runs.
		switch symbol {
		case tests + "/testdata/snapshotprogram.Setup":
			return violation
		case tests + "/testdata/snapshotprogram.SetupPlain":
			// The reference fixture uses panics in place of assertions.
			return stringPanic
		}
		return false
	}
	var op string
	if n := len(f.Path); n > 0 {
		op = f.Path[n-1].Label
	}
	switch symbol {
	case examples + "basic.TestCounter.func1", // increments done after unlocking
		examples + "race.PageHits",                        // updates hits and served separately
		batch + ".hits",                                   // same handler in the Run benchmark
		tests + ".TestSemaphore.func1",                    // counts actors inside without a lock
		tests + ".TestSyncMapRace.func1",                  // increments winners after the map changed
		tests + ".probeCounter", tests + ".TestCan.func1", // sets two elements separately
		tests + ".TestScenarioInvariantAfterSetup.func1": // writes on the second step
		// Only the registered invariant can fail between these updates.
		// Actor.Fatal and contract violations have other sites.
		return violation && model != nil && len(model.checkSites) == 1 && site == Violation(model.checkSites[0])
	case fixtures + "boundary_test.initialize":
		// The extra scheduling point before the first write exposes
		// the invariant that this operation establishes.
		return len(f.Path) == 1 && f.Path[0] == (Choice{Label: "init"}) &&
			violation && model != nil && len(model.checkSites) == 1 && site == Violation(model.checkSites[0])
	case examples + "ledger.Payments", fixtures + "slices.Initial":
		// Shared memory can stop between a credit and its audit, or
		// between updating the aliased array and recording its new name.
		return op == "write" && violation && model != nil && len(model.checkSites) == 1 && site == Violation(model.checkSites[0])
	case examples + "selectcase.QueuedResult":
		// Sending can fill the buffer before the worker records its length.
		return op == "channel" && violation && model != nil && len(model.checkSites) == 2 && site == Violation(model.checkSites[1])
	case tests + ".TestWaiters.func1":
		// The argument and the precondition count the waiters separately.
		return violation && op == "contract"
	case tests + ".lostUpdate":
		// The final read sees only one increment.
		return stringPanic && op == "read"
	case tests + ".indexed", tests + ".TestScratchWithoutLanes.func1", tests + ".TestScratchEntry.func1":
		// Scratch lasts one step, which the extra accesses can split.
		_, fault := f.Cause.(Fault) //nolint:errorlint // An escaping panic also unwraps to Fault.
		return fault && op == "read"
	case tests + ".TestDiscardStoppedTimer.func1",
		tests + ".TestTimerReachability.func1", tests + ".TestTimerReachability.func3":
		// Time can advance while loading the timer before Stop.
		return stringPanic && op == "Timer.Stop"
	}
	return false
}

var crossSeen sync.Map

func (o crossOptions) checkModes(cfg ModelConfig, scenario, input any, linear bool, prepare func(bool) search.Machine[ModelState]) error {
	if symcheck.Fault != 0 {
		return nil // the reduction is wrong on purpose
	}
	fullName := runtime.FuncForPC(reflect.ValueOf(scenario).Pointer()).Name()
	// A case can implement GoString, and the caller can reuse a pointer.
	var cacheKey any
	var config bytes.Buffer
	value := reflect.Indirect(reflect.ValueOf(input))
	if o == (crossOptions{}) && !linear && len(cfg.Overlay) == 0 && (!value.IsValid() || value.Comparable()) && gob.NewEncoder(&config).Encode(cfg) == nil {
		key := struct {
			scenario uintptr
			config   string
			input    any
			signs    string
		}{scenario: reflect.ValueOf(scenario).Pointer(), config: config.String()}
		if value.IsValid() {
			key.input = value.Interface()
			if statekey.NeedsCheck(value.Type()) {
				key.signs = statekey.Signs(key.input)
			}
		}
		if _, seen := crossSeen.Load(key); seen {
			return nil
		}
		cacheKey = key
	}
	var results [2]struct {
		model    *modelExecution
		fail     error
		complete bool
		wrong    []error
	}
	var wg sync.WaitGroup
	for i := range results {
		if i > 0 && cfg.SharedMemory {
			break
		}
		m := prepare(i > 0 || cfg.SharedMemory)
		r := &results[i]
		r.model = managed(m)
		// A reference step that ends the goroutine leaves this error.
		r.wrong = []error{errors.New("a callback exited its goroutine")}
		wg.Go(func() { r.fail, r.complete, r.wrong = o.compareModes(m) })
	}
	wg.Wait()
	plain, shared := results[0], results[1]
	wrong := plain.wrong
	for _, err := range shared.wrong {
		wrong = append(wrong, fmt.Errorf("shared memory: %w", err))
	}
	if plain.complete && shared.complete && (plain.fail == nil) != (shared.fail == nil) {
		if !expectedCrossFailure(fullName, len(cfg.Overlay) > 0, shared.model, plain.fail, shared.fail) {
			wrong = append(wrong, fmt.Errorf("the plain search returns %v, and with shared memory %v", plain.fail, shared.fail))
		}
	}
	if len(wrong) == 0 {
		if cacheKey != nil {
			crossSeen.Store(cacheKey, true)
		}
		return nil
	}
	return fmt.Errorf("crosscheck %s: %w", fullName, errors.Join(wrong...))
}

// compareModes returns the failure that the plain search of m finds, if any,
// and the disagreements of the other modes with it. complete is false when m
// has too many paths to compare.
func (o crossOptions) compareModes(m search.Machine[ModelState]) (fail error, complete bool, wrong []error) {
	// Without sites a failure is not minimized, which takes longer than
	// finding it.
	m.Site = nil
	// The lane walk only runs for a machine without changes that affect it.
	if factory := search.Bind(&m).WalkFactory; factory != nil {
		walk := factory(m)
		if search.Bind(&walk).SeenOnResume == nil {
			wrong = append(wrong, errors.New("symmetry does not use the lane walk"))
		}
	}
	runs, verifyRuns := crossRuns, crossVerify
	if o.probe {
		runs, verifyRuns = 1, 1
	}
	steps := cmp.Or(o.maxSteps, search.DefaultMaxSteps)
	probeSteps := min(steps, crossSteps)
	limit := Options{MaxRuns: runs, MaxSteps: steps}
	if search.Validate(&m, limit) != nil {
		// A progress condition needs the whole graph.
		limit.MaxRuns = 0
	}
	explore := func(m search.Machine[ModelState], opts Options) (st Stats, err error) {
		err = command.SearchFresh(func() error {
			var failure error
			st, failure = m.Explore(opts)
			if _, ok := failure.(search.IncompleteCoverage); ok {
				return nil
			}
			return failure
		})
		return st, err
	}
	full, fail := explore(m, limit)
	complete = fail != nil || full.Complete
	all, err := explore(m, Options{Exhaustive: true, MaxRuns: verifyRuns, MaxSteps: probeSteps})
	// A bounded exhaustive walk can find a failure even when every
	// merged search lost its path. A path limit alone proves no bug.
	if fail == nil && full.Complete && search.Has[*Failure](err) && !search.Has[search.PathLimit](err) {
		if same, issue := search.Fails(m, err, nil, probeSteps); issue == nil && same {
			wrong = append(wrong, fmt.Errorf("plain search missed exhaustive failure: %w", err))
		}
	}
	verify := err == nil && all.Complete
	// Compare the searches without the test of the symmetry, which would hide
	// a wrong merge by starting over.
	raw := m
	search.Bind(&raw).Untested = true
	for _, mode := range []struct {
		name  string
		opts  Options
		exact bool // visits as many states as the plain search
	}{
		{"partial order", Options{Reduction: ReductionPartialOrder}, true},
		{"dynamic order", Options{Reduction: ReductionDynamicOrder}, true},
		{"DPOR", Options{Reduction: ReductionDPOR}, false},
		{"DPOR with symmetry", Options{Reduction: ReductionDPOR, Symmetry: true}, false},
		{"entry", Options{Reduction: ReductionEntry}, false},
		{"auto", Options{Auto: true}, false},
		{"symmetry", Options{Symmetry: true}, false},
		{"partial order with symmetry", Options{Reduction: ReductionPartialOrder, Symmetry: true}, false},
		{"two workers", Options{Workers: 2}, true},
	} {
		mode.opts.MaxSteps = steps
		if !complete {
			// A different traversal can find a real failure beyond the baseline budget.
			mode.opts.MaxRuns = verifyRuns
			if mode.opts.Workers > 1 {
				continue
			}
		}
		if search.Validate(&raw, mode.opts) != nil {
			continue
		}
		got, err := explore(raw, mode.opts)
		if complete && (err == nil) != (fail == nil) {
			wrong = append(wrong, fmt.Errorf("%s returns %v, and the plain search %v", mode.name, err, fail))
			continue
		}
		if err != nil {
			// Several bugs can coexist. Each failure must still replay on the plain machine.
			same, issue := search.Fails(m, err, fail, steps)
			if issue != nil {
				continue // an incomparable value proves no disagreement
			}
			if !same {
				wrong = append(wrong, fmt.Errorf("%s reports a different failure: %w", mode.name, err))
			}
		}
		if complete && err == nil && mode.exact && got.States != full.States {
			wrong = append(wrong, fmt.Errorf("%s visits %d states, and the plain search %d", mode.name, got.States, full.States))
		}
		mode.opts.Verify = true
		if verify && search.Validate(&m, mode.opts) == nil {
			if _, err := explore(m, mode.opts); err != nil {
				if o.expectedSwap(mode.opts, err) {
					continue
				}
				wrong = append(wrong, fmt.Errorf("%s with Verify: %w", mode.name, err))
			}
		}
	}
	return fail, complete, wrong
}

// The lane driver checks the rejection separately on both machines.
// Verify with Auto probes symmetry alongside the other reductions.
// Only a direct rejection of the declared pair is expected, never a
// failure with a nested cause.
func (o crossOptions) expectedSwap(opts Options, err error) bool {
	v, ok := err.(search.SwapViolation) //nolint:errorlint // Only a direct swap rejection counts.
	return ok && opts.Verify && (opts.Symmetry || opts.Auto) && o.rejectedSwap != nil && v.Left == *o.rejectedSwap
}
