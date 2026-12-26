//go:build crosscheck

package schedtest

import (
	"bytes"
	"encoding/gob"
	"errors"
	"fmt"
	"reflect"
	"runtime"
	"strings"
	"sync"

	"github.com/loov/schedtest/internal/command"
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
func init() { crossCheck = checkModes }

const (
	// crossRuns bounds the paths of the plain search. Larger graphs
	// get bounded probes of the other modes.
	crossRuns = 5000
	// crossVerify and crossSteps bound the paths of an unmerged search and
	// their length. Verify repeats that search for each mode.
	crossVerify = 200
	crossSteps  = 100
)

// crossExempt lists the scenarios that pass a plain search and fail with
// SharedMemory, or the other way around, because of what they do. fails is
// part of the expected failure, so that another one still counts.
var crossExempt = map[string]struct{ fails, reason string }{
	"snapshotprogram.Setup":                           {"assert failed", "generated programs compare a snapshot to a field another actor can change between loads"},
	"basic.TestCounter.func1":                         {"invariant failed", "increments done outside the lock, so the invariant sees it late"},
	"race.PageHits":                                   {"invariant failed", "updates hits and served apart, without a lock"},
	"modeltest.lostUpdate":                            {"lost update", "is the example of a race that only SharedMemory finds"},
	"modeltest.TestSemaphore.func1":                   {"invariant failed", "counts the actors inside without a lock, and the semaphore admits two"},
	"modeltest.TestSyncMapRace.func1":                 {"invariant failed", "increments winners after the map changed"},
	"modeltest.probeCounter":                          {"invariant failed", "sets two array elements that the invariant expects to change together"},
	"modeltest.TestCan.func1":                         {"invariant failed", "sets two array elements that the invariant expects to change together"},
	"modeltest.TestScenarioInvariantAfterSetup.func1": {"invariant failed", "expects the first step to do the write, which now waits for a second one"},
	"modeltest.indexed":                               {"before overwrite", "Scratch lasts for one step, and its write and read become two"},
	"modeltest.TestScratchWithoutLanes.func1":         {"before overwrite", "Scratch lasts for one step, and its write and read become two"},
	"modeltest.TestScratchEntry.func1":                {"before overwrite", "Scratch lasts for one step, and its write and read become two"},
	"modeltest.TestDiscardStoppedTimer.func1":         {"already stopped", "loads the timer between AfterFunc and Stop, where an hour can pass"},
	"modeltest.TestTimerReachability.func1":           {"lost first timer", "loads the timer between Reset and Stop, where an hour can pass"},
	"modeltest.TestTimerReachability.func3":           {"lost fired timer", "loads the timer between Reset and Stop, where an hour can pass"},
	"modeltest.TestWaiters.func1":                     {"requires failed", "counts the waiters twice without a lock, once for the argument and once for the contract"},
	"modeltest.TestRecoveredRuntimeErrorLoop.func1":   {"no scheduling point", "loops without a scheduling point, which its loads then add"},
}

var crossSeen sync.Map

func checkModes(cfg ModelConfig, scenario, input any, linear bool, prepare func(bool) Machine[ModelState]) error {
	if symcheck.Fault != 0 {
		return nil // the reduction is wrong on purpose
	}
	fullName := runtime.FuncForPC(reflect.ValueOf(scenario).Pointer()).Name()
	name := fullName[strings.LastIndexByte(fullName, '/')+1:]
	// A case can implement GoString, and the caller can reuse a pointer.
	var cacheKey any
	var config bytes.Buffer
	value := reflect.Indirect(reflect.ValueOf(input))
	if !linear && len(cfg.Overlay) == 0 && (!value.IsValid() || value.Comparable()) && gob.NewEncoder(&config).Encode(cfg) == nil {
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
		// A reference step that ends the goroutine leaves this error.
		r.wrong = []error{errors.New("a callback exited its goroutine")}
		wg.Go(func() { r.fail, r.complete, r.wrong = compareModes(m) })
	}
	wg.Wait()
	plain, shared := results[0], results[1]
	wrong := plain.wrong
	for _, err := range shared.wrong {
		wrong = append(wrong, fmt.Errorf("shared memory: %w", err))
	}
	if plain.complete && shared.complete && (plain.fail == nil) != (shared.fail == nil) {
		exempt, ok := crossExempt[name]
		// In the snapshot fixtures, a shared load after close can let a
		// peer change a contract input. Can can also see a held lock
		// between field updates. Compare reductions within each mode.
		snapshot := fullName == "github.com/loov/schedtest/internal/modeltest/testdata/snapshotprogram.Setup" && len(cfg.Overlay) > 0 && has[Violation](shared.fail)
		if err := errors.Join(plain.fail, shared.fail); !snapshot && (!ok || !strings.Contains(err.Error(), exempt.fails)) {
			wrong = append(wrong, fmt.Errorf("the plain search returns %v, and with shared memory %v", plain.fail, shared.fail))
		}
	}
	if len(wrong) == 0 {
		if cacheKey != nil {
			crossSeen.Store(cacheKey, true)
		}
		return nil
	}
	return fmt.Errorf("crosscheck %s: %w", name, errors.Join(wrong...))
}

// compareModes returns the failure that the plain search of m finds, if any,
// and the disagreements of the other modes with it. complete is false when m
// has too many paths to compare.
func compareModes(m Machine[ModelState]) (fail error, complete bool, wrong []error) {
	// Without sites a failure is not minimized, which takes longer than
	// finding it.
	m.Site = nil
	// The lane walk only runs for a machine without changes that affect it.
	if m.walkFactory != nil && m.walkFactory(m).seenOnResume == nil {
		wrong = append(wrong, errors.New("symmetry does not use the lane walk"))
	}
	limit := Options{MaxRuns: crossRuns}
	if m.validate(limit) != nil {
		// A progress condition needs the whole graph.
		limit = Options{}
	}
	explore := func(m Machine[ModelState], opts Options) (st Stats, err error) {
		err = command.SearchFresh(func() error {
			var failure error
			st, failure = m.Explore(opts)
			if _, ok := failure.(incompleteCoverage); ok {
				return nil
			}
			return failure
		})
		return st, err
	}
	full, fail := explore(m, limit)
	complete = fail != nil || full.Complete
	all, err := explore(m, Options{Exhaustive: true, MaxRuns: crossVerify, MaxSteps: crossSteps})
	verify := err == nil && all.Complete
	// Compare the searches without the test of the symmetry, which would hide
	// a wrong merge by starting over.
	raw := m
	raw.untested = true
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
		if !complete {
			// A different traversal can find a real failure beyond the baseline budget.
			mode.opts.MaxRuns = crossVerify
			if mode.opts.Workers > 1 {
				continue
			}
		}
		if m.validate(mode.opts) != nil {
			continue
		}
		if mode.opts.Reduction == ReductionPartialOrder && mode.opts.Symmetry {
			// Explore refuses this mode for steps that the walk cannot cache.
			if walk := m.walkFactory(m); walk.startTogether == nil || !walk.startTogether() {
				continue
			}
		}
		got, err := explore(raw, mode.opts)
		if complete && (err == nil) != (fail == nil) {
			wrong = append(wrong, fmt.Errorf("%s returns %v, and the plain search %v", mode.name, err, fail))
			continue
		}
		if err != nil {
			// Several bugs can coexist. Each failure must still replay on the plain machine.
			same, issue := m.fails(err, fail, defaultMaxSteps)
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
		if verify && m.validate(mode.opts) == nil {
			if _, err := explore(m, mode.opts); err != nil {
				wrong = append(wrong, fmt.Errorf("%s with Verify: %w", mode.name, err))
			}
		}
	}
	return fail, complete, wrong
}
