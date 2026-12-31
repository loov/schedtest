package schedtest

import (
	"errors"
	"fmt"
	"reflect"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"testing/synctest"
	"time"
)

// Scheduler holds the actors and callbacks for one path. Register them during
// setup. Callbacks run on the scheduler goroutine while each actor is
// blocked or has returned.
type Scheduler struct {
	nativeWait bool
	// Before runs just before the chosen operation. Check runs after the
	// operation and any goroutines it woke have blocked or returned.
	Before func(Choice)
	Check  func() error

	// State enables pruning. Add all data that can affect future behavior,
	// including actor locals. The scheduler includes gates and completion.
	// Without State, Search tries every path without merging any states.
	State func(*State)

	// Delay offers a positive fake clock advance alongside actor steps.
	// Return zero when no timer is pending.
	Delay func() time.Duration

	// Nudge wakes waiters after each step. A change to State or actor
	// readiness indicates a missed wakeup. Requires State.
	Nudge func()

	// WakeState replaces State only for the before and after comparisons
	// around Nudge. Omit scratch values that a waiter may recompute before
	// going back to sleep. Actor readiness is always compared.
	WakeState func(*State)

	// Blocked checks a path with unfinished actors and no choices.
	// By default this is a deadlock. Return nil to allow the wait.
	Blocked func() error

	// Stop runs at the end of every path, including pruned paths. Unblock
	// any calls in progress here. The scheduler releases step gates itself.
	Stop func()

	scenario bool
	started  bool
	progress func() bool
	pending  bool
	final    func() error // Machine.Terminal of a plan
	actors   []*Actor
	locks    []*Mutex
	nextCond int
	stopping bool
	teardown sync.Mutex // serializes Mutex bookkeeping while actors unwind
	scratch  *State
	failure  error

	orderedStop bool         // native replay prechecked cleanup in registration order
	transition  func() error // evaluated after Check, like Machine.CheckTransition

	// predicates holds the Scenario.Predicate names seen during setup.
	predicates map[string]bool
}

// Actor controls one goroutine. Only that goroutine may call Step or Choose.
type Actor struct {
	name       string
	exitOnStop bool
	id         int
	runOwner   *Scheduler
	frame      *trackedFrame
	call       atomic.Pointer[nativeCall]
	run        func(*Actor)
	failure    error
	gate       chan int
	published  atomic.Uint32
	inbox      offer
	stopped    bool // actor has already seen its gate close
	stepped    bool // actor has parked since its entry; Track is too late

	// An actor publishes its offer before blocking on the gate.
	offer
	done               bool
	needsPoll, polling bool
}

// An actor publishes an offer or its return. Only settle consumes
// offers. The return remains visible to teardown.
const (
	inboxEmpty uint32 = iota
	inboxOffer
	actorReturned
)

// offer describes a parked actor's next operation and the conditions that make
// it runnable.
type offer struct {
	poll     func() int
	code     uint64
	site     uintptr
	label    string
	variants int
	lock     *Mutex
	cond     *Cond
	digest   uint64
	timer    *Timer
}

// Go registers an actor. Actors start together after setup returns. Call
// Step or Choose before the first operation.
func (r *Scheduler) Go(fn func(*Actor)) *Actor {
	r.requireSetup("Go")
	if fn == nil {
		panic(misuse("schedtest: nil actor"))
	}
	a := &Actor{exitOnStop: r.scenario, id: len(r.actors), runOwner: r, run: fn, gate: make(chan int)}
	r.actors = append(r.actors, a)
	return a
}

// Index returns the zero-based registration index for this path.
func (a *Actor) Index() int { return a.id }

// Ready reports whether the actor is offering a step. Call from a Scheduler callback.
func (a *Actor) Ready() bool {
	if a.needsPoll {
		a.refresh()
	}
	if a.timer != nil {
		return !a.timer.stopped.Load() && a.timer.remaining() == 0
	}
	return a.variants > 0 && (a.lock == nil || a.lock.owner == nil) && (a.cond == nil || !a.cond.waiting[a.id])
}

// Step waits for permission to perform one operation. Return from the actor
// if Step returns false, which means the path is being torn down. An actor
// that steps again after that exits as if by runtime.Goexit.
func (a *Actor) Step(label string) bool { return a.choose(label, 1, callerSite(1)) >= 0 }

// Choose offers n variants of one operation and waits for the scheduler.
// It returns a variant in [0,n), or -1 during teardown. Use a stable label
// identifying the operation so replay can detect changes to the choices.
// The state key includes the line that calls Step or Choose. When a helper
// wraps the call, every caller shares the helper's line, so pass each
// caller's label through to keep them apart.
func (a *Actor) Choose(label string, n int) int {
	return a.choose(label, n, callerSite(1))
}

// ChooseNamed behaves like Choose with len(names) alternatives. Scripts
// can select an alternative by name. Keep names unique and unchanged
// until the call returns.
func (a *Actor) ChooseNamed(label string, names []string) int {
	return a.choose(label, len(names), callerSite(1))
}

// choose parks the actor with n alternatives offered at site.
func (a *Actor) choose(label string, n int, site uintptr) int {
	if n <= 0 {
		panic(misuse("schedtest: Choose needs at least one variant"))
	}
	return a.park(offer{label: label, variants: n, site: site})
}

// callerSite returns the call site skip frames above its caller. The state
// key includes it, so equal labels at different lines stay distinct.
func callerSite(skip int) uintptr {
	var pc [1]uintptr
	runtime.Callers(skip+2, pc[:])
	return pc[0]
}

// park publishes the next operation and waits for a variant or the end of the
// path. A second park after the end exits, so a loop that ignores -1 cannot
// spin through teardown.
func (a *Actor) park(o offer) int {
	if a.stopped {
		a.exit()
	}
	a.stepped = true
	a.inbox = o
	a.published.Store(inboxOffer)
	v, ok := <-a.gate
	if !ok {
		a.stopped = true
		if a.exitOnStop {
			a.exit()
		}
		return -1
	}
	return v
}

// exit ends an actor whose path has ended. Its parked operation can
// itself be a deferred call unwinding an earlier Goexit from testing.
// Let the outer defer inspect both calls in that case.
func (a *Actor) exit() {
	runtime.Goexit()
}

// requireSetup panics after setup returns. The scheduler reads the actor
// and lock lists without synchronization and sizes waiter sets
// from the actor count.
func (r *Scheduler) requireSetup(op string) {
	if r.started {
		panic(misuse("schedtest: call " + op + " during setup, before the actors start"))
	}
}

// start launches the registered actors inside the current synctest bubble.
func (r *Scheduler) start() {
	for _, a := range r.actors {
		go func() {
			returned := false
			defer a.published.Store(actorReturned)
			defer func() {
				if v := recover(); v != nil {
					a.recordPanic(v, actorPanic)
				} else if !returned && endedTest() {
					a.recordPanic(misuse("schedtest: the actor ended its goroutine with FailNow, Fatal, SkipNow or Skip of package testing, which only the test goroutine may call; use Actor.Fatal to fail the path"), actorPanic)
				}
			}()
			a.run(a)
			returned = true
		}()
	}
	r.settle()
}

var goexitEntry = reflect.ValueOf(runtime.Goexit).Pointer()

// endedTest reports whether package testing is ending the goroutine. Call it
// from a deferred function while runtime.Goexit runs, which leaves the stack
// in place. An actor may call runtime.Goexit itself, and deferred calls can
// nest several, so look at the caller of each Goexit on the stack.
func endedTest() bool {
	var buf [64]uintptr
	pc := buf[:]
	n := runtime.Callers(1, pc)
	for n == len(pc) {
		pc = make([]uintptr, 2*len(pc))
		n = runtime.Callers(1, pc)
	}
	// Callers returns the addresses after the calls.
	for i := range n - 1 {
		if f := runtime.FuncForPC(pc[i] - 1); f == nil || f.Entry() != goexitEntry {
			continue
		}
		caller := runtime.FuncForPC(pc[i+1] - 1).Name()
		// The path of another package that starts like this has a slash.
		if strings.HasPrefix(caller, "testing.") && !strings.Contains(caller, "/") {
			return true
		}
	}
	return false
}

// recordPanic keeps the first failure even if unwinding panics too.
func (a *Actor) recordPanic(v any, origin panicOrigin) {
	if a.failure != nil {
		return
	}
	// Formatting the panic or inspecting its error chain may itself
	// end this goroutine. Publish a failure even in that case.
	defer func() {
		if a.failure == nil {
			a.failure = callbackExit()
		}
	}()
	a.failure = panicError(v)
	if p, ok := find[*panicFailure](a.failure); ok {
		p.origin = origin
		if a.runOwner.stopping {
			p.origin = cleanupPanic
		}
	}
}

// settle waits for actors to block or return before reading their offers. A
// timer can wake a sleeper without a send on its gate.
func (r *Scheduler) settle() {
	synctest.Wait()
	for i, a := range r.actors {
		// Fatal records the failure before Goexit runs defers, which
		// may block before the actor can publish its return.
		if r.failure == nil && a.failure != nil {
			r.failure = fmt.Errorf("actor %d: %w", i, a.failure)
		}
		if a.done || a.variants > 0 || a.poll != nil {
			a.needsPoll = a.poll != nil
			continue
		}
		switch a.published.Load() {
		case inboxOffer:
			a.offer = a.inbox
			a.inbox = offer{}
			a.published.Store(inboxEmpty)
			if a.frame != nil && r.State != nil {
				a.frame.pending = true
			}
			a.needsPoll = a.poll != nil
		case actorReturned:
			a.done = true
		default:
			r.nativeWait = true
		}
	}
	if r.failure != nil {
		return
	}
	// Publish all offers before an Await callback asks about another
	// actor. Ready refreshes dependencies on demand, once per settle.
	for _, a := range r.actors {
		if a.frame != nil && a.frame.pending {
			a.frame.pending = false
			a.digest = a.frame.snapshot(r.scratch)
		}
		if a.needsPoll {
			a.refresh()
		}
	}
}

// choices appends the ready actors and the earliest available clock advance.
func (r *Scheduler) choices(choices []alternative) []alternative {
	var delay time.Duration
	if r.Delay != nil {
		delay = r.Delay()
	}
	for i, a := range r.actors {
		if a.timer != nil && !a.timer.stopped.Load() {
			if d := a.timer.remaining(); d > 0 && (delay <= 0 || d < delay) {
				delay = d
			}
		}
		if a.Ready() {
			choices = append(choices, alternative{Choice{Actor: i, Label: a.label}, a.variants})
		}
	}
	if delay > 0 {
		choices = append(choices, alternative{Choice{Actor: -1, Delay: delay}, 1})
	}
	return choices
}

// advance runs the selected actor or advances the clock, then checks the
// settled state.
func (r *Scheduler) advance(c Choice) error {
	if r.Before != nil {
		r.Before(c)
	}
	if c.Actor < 0 {
		// synctest counts nanoseconds since the Unix epoch. An overflow
		// clamps Sleep to the last tick, leaving the deadline pending
		// and a second Sleep there can crash the runtime.
		if int64(c.Delay) > 1<<63-1-time.Now().UnixNano() {
			return Limitation("clock advance exceeds synctest time")
		}
		time.Sleep(c.Delay)
	} else {
		a := r.actors[c.Actor]
		// A native wait can suspend this operation before the actor
		// publishes its next offer. Keep the operation in the state key.
		a.offer = offer{label: a.label, site: a.site}
		a.gate <- c.Variant
	}
	r.settle()
	if r.failure != nil {
		return r.failure
	}
	if r.Check != nil {
		if r.scratch != nil && r.scratch.profile != nil {
			r.scratch.profile.Checks++
		}
		if err := r.Check(); err != nil {
			return err
		}
	}
	if r.transition != nil {
		if err := r.transition(); err != nil {
			return err
		}
	}
	if r.pending && r.progress() {
		r.pending = false
	}
	return nil
}

var errLostWakeup = errors.New("lost wakeup: a nudge changed the state")

// nudge wakes waiters and reports a missed wakeup if the observable state
// changes. Without WakeState the comparison also gives the search its key.
func (r *Scheduler) nudge() (uint64, error) {
	encode := r.State
	if r.WakeState != nil {
		encode = r.WakeState
	}
	h := r.hashWith(encode)
	r.Nudge()
	r.settle()
	if r.failure != nil {
		return 0, r.failure
	}
	if r.hashWith(encode) != h {
		return 0, errLostWakeup
	}
	return h, nil
}

// terminal checks for blocked actors and unmet progress conditions when no
// choices remain. The Terminal of a plan decides whether actors may stay
// blocked. A deadlock it reports gets the label of the blocked actor.
func (r *Scheduler) terminal(initial bool) error {
	var final error
	var blocked Deadlock
	if r.final != nil {
		final = r.final()
		if final != nil {
			var ok bool
			if blocked, ok = find[Deadlock](final); !ok {
				return final
			}
		}
	}
	for i, a := range r.actors {
		if !a.finished() && (final == nil || blocked == Deadlock(i)) {
			if initial && r.Nudge != nil {
				if _, err := r.nudge(); err != nil {
					return err
				}
			}
			if final == nil && r.Blocked != nil {
				if err := r.Blocked(); err != nil {
					return err
				}
				break
			}
			if r.final != nil && final == nil {
				break
			}
			if final == nil {
				final = Deadlock(i)
			}
			if a.variants == 0 && a.poll == nil {
				// The label belongs to the step before the native wait.
				if a.label == "" {
					return fmt.Errorf("%w in a native wait before its first step", final)
				}
				return fmt.Errorf("%w in a native wait after %q", final, a.label)
			}
			return fmt.Errorf("%w at %q", final, a.label)
		}
	}
	if final == nil && r.pending {
		return ProgressError{-1}
	}
	return final
}

// stop runs the cleanup hook and releases parked actors before leaving the
// bubble.
func (r *Scheduler) stop() {
	r.stopping = true
	if r.Stop != nil {
		func() { defer catchPanic(&r.failure); r.Stop() }()
	}
	// A deferred unlock can span a cancelled reacquisition. Give each
	// such actor the mutex for its defers only, before releasing the
	// holder. An unused unlock must never transfer to another actor.
	for _, a := range r.actors {
		m := a.lock
		if m == nil || m.acquired == nil || !m.acquired[a.id] {
			continue
		}
		synctest.Wait()
		owner := m.owner
		m.owner = a
		close(a.gate)
		synctest.Wait()
		if m.owner != nil && a.published.Load() != actorReturned && r.failure == nil {
			r.failure = Limitation(fmt.Sprintf("actor %d blocked while unwinding a cancelled lock", a.id))
		}
		m.owner = owner
		a.gate = nil
	}
	for _, a := range r.actors {
		if a.gate != nil {
			close(a.gate)
			if r.orderedStop {
				synctest.Wait()
			}
		}
	}
	synctest.Wait()
	// Released actors return or exit. One still running is blocked in a
	// native wait, and synctest would panic when the bubble ends.
	for i, a := range r.actors {
		if r.failure == nil && a.published.Load() != actorReturned {
			// The label belongs to the step before the native wait.
			where := fmt.Sprintf("after %q", a.label)
			if a.label == "" {
				where = "before its first step"
			}
			r.failure = fmt.Errorf("actor %d is still blocked in a native wait %s when the path ended; release the wait in Scheduler.Stop", i, where)
		}
	}
}

// catchPanic captures the stack in the panicking goroutine before synctest
// tears down the run.
func catchPanic(err *error) {
	if v := recover(); v != nil {
		*err = panicError(v)
	}
}

func panicError(v any) error {
	fair, fromAction := v.(fairPanic)
	if fromAction {
		v = fair.value
	}
	if p, ok := v.(modelPanic); ok {
		return p
	}
	if msg, ok := v.(contractViolation); ok {
		return Violation(msg)
	}
	if msg, ok := v.(limitation); ok {
		return Limitation("model: " + string(msg))
	}
	_, misused := v.(misuse)
	value, _ := v.(error)
	text, complete := formatText("%v", v)
	return &panicFailure{
		raw:        v,
		incomplete: !complete,
		payload:    nativePayload(v, text),
		message:    "panic: " + text,
		stack:      string(debug.Stack()),
		value:      sound(value),
		misuse:     misused,
		fairAction: fromAction,
	}
}

// misuse is the panic value for a call that breaks a schedtest API
// contract, such as Go after setup. The failure it causes is reported
// but never matched or minimized, because it says nothing about the code
// under test.
type misuse string

// finished reports whether the actor returned or its timer was canceled.
func (a *Actor) finished() bool {
	return a.done || a.timer != nil && a.timer.stopped.Load()
}

// Await blocks until the scheduler selects a variant. The scheduler calls
// count while the actors are idle because another step can change which
// variants are ready. Dependencies through Ready must be acyclic.
func (a *Actor) Await(label string, count func() int) int {
	if count == nil {
		panic(misuse("schedtest: nil Await callback"))
	}
	return a.park(offer{label: label, poll: count, site: callerSite(1)})
}

// refresh polls the parked operation again and invalidates its cached gate ID
// when the variant count changes.
func (a *Actor) refresh() {
	if a.polling {
		panic(misuse("schedtest: cycle in Await readiness callbacks"))
	}
	a.polling = true
	n := a.poll()
	a.polling, a.needsPoll = false, false
	if n < 0 {
		panic(misuse("schedtest: negative ready count"))
	}
	if n != a.variants {
		a.variants = n
		a.code = 0
	}
}
