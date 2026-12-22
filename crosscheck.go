//go:build crosscheck

package schedtest

import (
	"errors"
	"fmt"
	"reflect"
	"runtime"
	"strings"
	"sync"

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
	// crossRuns bounds the paths of the plain search. A scenario with more
	// is skipped.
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

func checkModes(cfg ModelConfig, scenario, input any) error {
	if symcheck.Fault != 0 {
		return nil // the reduction is wrong on purpose
	}
	if len(cfg.Overlay) > 0 {
		// Each compile loads every package again.
		return nil
	}
	name := runtime.FuncForPC(reflect.ValueOf(scenario).Pointer()).Name()
	name = name[strings.LastIndexByte(name, '/')+1:]
	if _, seen := crossSeen.LoadOrStore(fmt.Sprintf("%s %#v %#v", name, cfg, input), true); seen {
		return nil
	}
	configs := []ModelConfig{cfg}
	if !cfg.SharedMemory {
		cfg.SharedMemory = true
		configs = append(configs, cfg)
	}
	var results [2]struct {
		fail     error
		complete bool
		wrong    []error
	}
	var wg sync.WaitGroup
	for i, cfg := range configs {
		if m, err := cfg.prepare(scenario, input); err == nil {
			r := &results[i]
			wg.Go(func() { r.fail, r.complete, r.wrong = compareModes(m) })
		} else if i > 0 {
			results[i].wrong = []error{err}
		}
	}
	wg.Wait()
	plain, shared := results[0], results[1]
	wrong := plain.wrong
	for _, err := range shared.wrong {
		wrong = append(wrong, fmt.Errorf("shared memory: %w", err))
	}
	if plain.complete && shared.complete && (plain.fail == nil) != (shared.fail == nil) {
		exempt, ok := crossExempt[name]
		if err := errors.Join(plain.fail, shared.fail); !ok || !strings.Contains(err.Error(), exempt.fails) {
			wrong = append(wrong, fmt.Errorf("the plain search returns %v, and with shared memory %v", plain.fail, shared.fail))
		}
	}
	if len(wrong) == 0 {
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
	full, fail := m.Explore(limit)
	if fail == nil && !full.Complete {
		return nil, false, wrong
	}
	all, err := m.Explore(Options{Exhaustive: true, MaxRuns: crossVerify, MaxSteps: crossSteps})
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
		{"auto", Options{Auto: true}, false},
		{"symmetry", Options{Symmetry: true}, false},
		{"partial order with symmetry", Options{Reduction: ReductionPartialOrder, Symmetry: true}, false},
		{"two workers", Options{Workers: 2}, true},
	} {
		if m.validate(mode.opts) != nil {
			continue
		}
		if mode.opts.Reduction == ReductionPartialOrder && mode.opts.Symmetry {
			// Explore refuses this mode for steps that the walk cannot cache.
			if walk := m.walkFactory(m); walk.startTogether == nil || !walk.startTogether() {
				continue
			}
		}
		got, err := raw.Explore(mode.opts)
		if (err == nil) != (fail == nil) {
			wrong = append(wrong, fmt.Errorf("%s returns %v, and the plain search %v", mode.name, err, fail))
			continue
		}
		if err == nil && mode.exact && got.States != full.States {
			wrong = append(wrong, fmt.Errorf("%s visits %d states, and the plain search %d", mode.name, got.States, full.States))
		}
		mode.opts.Verify = true
		if verify && m.validate(mode.opts) == nil {
			if _, err := m.Explore(mode.opts); err != nil {
				wrong = append(wrong, fmt.Errorf("%s with Verify: %w", mode.name, err))
			}
		}
	}
	return fail, true, wrong
}
