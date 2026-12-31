package schedtest

import (
	"cmp"
	"fmt"
	"go/types"
	"runtime"
	"slices"
	"strings"
	"syscall"

	"github.com/loov/schedtest/internal/contract"
	"github.com/loov/schedtest/internal/gosource"
	"github.com/loov/schedtest/internal/search"
	"golang.org/x/tools/go/ssa"
)

// intrinsicUse records what a modeled call needs from analysis.
type intrinsicUse uint32

const (
	needsBacking intrinsicUse = 1 << iota
	needsGuard
	needsTryLocks
	needsContexts
	needsClock
	needsWaiters
	needsProbes
	needsPool
	needsHolders
	needsSyncState
	deferrable // a defer statement can call it
	spawnable  // a go statement can call it
	// asserts marks a call that fails the current actor through testing.T or
	// Actor.
	asserts
	// invisible marks a call that no other actor can observe or influence
	// through synchronization, or that calls act itself when one can. See
	// gap for what depends on it.
	invisible
	// quiet marks a call that runs no code of the program and before which the
	// program has no switch point, so that a directive needs none for it. See
	// directiveParks, which follows those with a copy in errorModels.
	quiet
	// takesCallee marks a call whose first word is the called value. The
	// other words are the arguments.
	takesCallee
	// stopsTimer marks a call that stops or resets a timer or stops a context
	// callback. The clock stands still in the gap before it, see timerGap.
	stopsTimer

	// The rest is what the lane checks may assume, see model_lanekept.go. An
	// operation without a flag gets the answer that is always correct.

	// computes marks a call that only computes a value from its arguments and
	// keeps none of them.
	computes
	// computesPlain is computes for a program without error types, whose
	// methods the call would run.
	computesPlain
	// total marks a call that computes its value for all arguments. TestTotal
	// checks it.
	total
	// comparesNone marks a call that compares no reference with another, except for
	// one that its caller names.
	comparesNone
	// comparesWord marks a call that compares the word at its first argument,
	// which can hold a reference.
	comparesWord
	// comparesAny marks a call that compares two values as Go does, which
	// panics for some values in an interface.
	comparesAny
	// unordered marks a call whose result and effect do not depend on the
	// order of what its arguments lead to. An atomic only keeps a reference.
	unordered
	// describes marks a call that fails at most with a message, which may show
	// anything.
	describes
	// writesNone marks a call that stores nothing in a variable that its
	// arguments lead to, apart from what methods of the program do. A call that
	// computes stores nothing either.
	writesNone
	// writesFirst and writesSecond mark a call that stores at most in the
	// variable at its first or at its second argument.
	writesFirst
	writesSecond
)

// gapRule says whether an operation needs a gap before it, because running it
// together with an earlier act hides an order that Go allows. See split. The
// zero value is no decision, which TestIntrinsicGaps refuses.
type gapRule uint8

const (
	// noGap is for an operation that parks by itself or that has a reason in
	// TestIntrinsicGaps to stay in the step.
	noGap gapRule = 1 + iota
	gapBefore
	gapUnlock  // of a mutex or a write lock
	gapRUnlock // of a read lock
	gapCount   // of a WaitGroup
)

// programCode says which code of the program an operation runs, now or later. The
// lane scan has to follow that code, see laneBody.runsCode. TestIntrinsicCode
// checks that every operation with such a handler says so.
type programCode uint8

const (
	noCode       programCode = iota
	argumentCode             // the functions among its arguments
	startedCode              // functions that the program passed to an earlier call
	methodCode               // methods of the errors among its arguments, see errorModels
	lockerCode               // methods of the Locker of a Cond
	factoryCode              // the function in ModelConfig.Pools
)

// mode is where an operation runs.
type mode uint8

const (
	inActor mode = iota
	inSetup
	inInvariant // also in a predicate, which are both read-only
	inProbe     // in a predicate that Can runs on a copy of the state
	inContract  // executor.outer is the mode around the contract
	numModes
)

// behavior is what an operation does in one mode. The zero value is no decision,
// which TestIntrinsicModes refuses.
type behavior uint8

const (
	runs     behavior = 1 + iota
	parks             // waits for its turn in executor.park, which fails outside an actor
	fails             // runs until it does something that the mode forbids, such as a write
	refuses           // fails with the refusal of the entry before it does anything
	asAround          // does what it does in the mode around the contract
	skips             // does nothing, since the contract took nothing to release
	peeks             // says whether it would get the lock and does not take it
	waits             // sees the lock free and does not take it, see waitLock
	blocks            // makes the predicate false
	tries             // takes a free lock and makes the predicate false otherwise
)

// modes lists the behavior of an operation in each mode. A call that leaves one
// out does not compile.
func modes(actor, setup, invariant, probe, contract behavior) [numModes]behavior {
	return [numModes]behavior{actor, setup, invariant, probe, contract}
}

var anywhere = modes(runs, runs, runs, runs, runs)
var setupOnly = modes(refuses, runs, refuses, refuses, refuses)

// intrinsic describes an operation implemented by the model runtime.
// Calls to it need no compiled Go function body.
type intrinsic struct {
	name string // its key in intrinsics
	// run executes the operation. The call is nil for a deferred one, whose
	// operands were evaluated earlier.
	run  handler
	use  intrinsicUse
	gap  gapRule // the start of a contract gets its own, see operands
	code programCode
	in   [numModes]behavior
	// refusal is the failure in a mode where the entry refuses to run. It can
	// name the mode with %s.
	refusal string // reported as misuse
	// label is the gate of an actor that stopped in the gap.
	label string
}

type handler func(v *executor, how behavior, c *ssa.CallCommon, a words) (int64, outcome)

// words holds the operands of an operation. It is an array, so that the
// caller's copy does not escape through the table.
type words = [4]int64

// outcome says how an operation left the actor.
type outcome uint8

const (
	finished outcome = iota // the result is ready
	stopped                 // the actor parked, or the path ends
	entered                 // the actor continues elsewhere and returns to the call, if at all, with the result
	spawned                 // finished, and others can run first
)

// is reports whether op is the operation of that name.
// A nil op means the call has no intrinsic.
func (op *intrinsic) is(name string) bool { return op != nil && op.name == name }

// has reports whether op has the flag use.
func (op *intrinsic) has(use intrinsicUse) bool { return op != nil && op.use&use != 0 }

// chooses reports whether op is one of the steps that a scenario asks for.
func (op *intrinsic) chooses() bool {
	return op.is("schedtest.Actor.Step") || op.is("schedtest.Actor.Choose") || op.is("schedtest.Actor.ChooseNamed")
}

// startsDirective reports whether op starts a contract or a snapshot.
func (op *intrinsic) startsDirective() bool {
	return op.is("contract.begin") || op.is("contract.snapshotBegin")
}

// String returns the name, or an empty string for a nil op.
func (op *intrinsic) String() string {
	if op == nil {
		return ""
	}
	return op.name
}

// intrinsics lists the library and schedtest calls that the model runs itself.
// Analysis resolves or rejects other calls before execution.
//
// The first three are not library functions: the close builtin, a call of
// a context's cancel function and a call of the function that
// context.AfterFunc returns.
var intrinsics map[string]*intrinsic

// A word operation can fail unless its adapter explicitly promises
// to return a result for all inputs, including at the allocation limit.
type wordOperation struct {
	use intrinsicUse
	run wordFunc
}

const partial intrinsicUse = 0

// The handlers reach code that looks up an operation, so an initializer in the
// declaration would be a cycle.
func init() {
	// Registration through a copied Scenario still uses the original
	// embedded Scheduler. A nil or unrelated Scheduler cannot register on this one.
	register := func(run handler) *intrinsic {
		return &intrinsic{
			use: comparesNone, gap: noGap, in: setupOnly, refusal: "registration in %s",
			run: func(v *executor, how behavior, c *ssa.CallCommon, a words) (int64, outcome) {
				if notNil(v.Load(a[0])) != v.runAddr {
					panic(limitation("registration on another Scheduler"))
				}
				return run(v, how, c, a)
			},
		}
	}
	intrinsics = map[string]*intrinsic{
		"close": {run: effect(func(v *executor, a words) { v.closeChannel(a[0]) }), use: deferrable | spawnable | invisible | comparesNone, gap: gapBefore, in: modes(runs, runs, fails, runs, fails)},

		"context.cancel": {run: blocking((*executor).cancel), use: writesNone | deferrable | spawnable | invisible | takesCallee | comparesNone, gap: gapBefore, code: startedCode, in: modes(runs, runs, refuses, runs, refuses), refusal: "cancel in %s"},
		"context.stop":   {run: compute(func(v *executor, a words) int64 { return v.stopContext(a[0]) }), use: stopsTimer | writesNone | deferrable | spawnable | takesCallee | comparesNone, gap: gapBefore, code: startedCode, in: modes(runs, runs, refuses, runs, refuses), refusal: "context.AfterFunc stop in %s"},

		"runtime.Gosched": {run: blocking((*executor).gosched), use: invisible | comparesNone, gap: noGap, in: modes(parks, runs, parks, parks, asAround)},
		"runtime.Goexit":  {run: (*executor).goexit, use: invisible | comparesNone, gap: noGap, in: modes(runs, refuses, refuses, refuses, refuses), refusal: "runtime.Goexit outside an actor"},

		"contract.check":         {run: (*executor).checkContract, use: writesNone | invisible | quiet | comparesNone, gap: noGap, in: anywhere},
		"contract.unwinding":     {run: compute(func(v *executor, _ words) int64 { return boolWord(v.unwinding()) }), use: invisible | quiet | comparesNone, gap: noGap, in: anywhere},
		"contract.begin":         {run: compute(func(v *executor, a words) int64 { return boolWord(v.beginContract(a[0] != 0)) }), use: writesNone | invisible | quiet | comparesNone, gap: noGap, in: anywhere},
		"contract.end":           {run: effect(func(v *executor, _ words) { v.leaveContract() }), use: invisible | quiet | comparesNone, gap: noGap, in: anywhere},
		"contract.snapshotBegin": {run: (*executor).beginSnapshot, use: invisible | quiet | comparesNone, gap: noGap, in: anywhere},
		"contract.snapshotEnd":   {run: effect(func(v *executor, _ words) { v.leaveContract() }), use: invisible | quiet | comparesNone, gap: noGap, in: anywhere},
		"contract.Held":          {run: ownsLock(func(addr int64) int64 { return addr }), use: writesNone | needsHolders | invisible | quiet | comparesNone, gap: noGap, in: modes(runs, runs, refuses, runs, runs), refusal: "an invariant has no current actor to ask Held about"},
		"contract.RHeld":         {run: ownsLock(func(addr int64) int64 { return -addr }), use: writesNone | needsHolders | invisible | quiet | comparesNone, gap: noGap, in: modes(runs, runs, refuses, runs, runs), refusal: "an invariant has no current actor to ask RHeld about"},
		"contract.MutexLocked":   {run: lockState(func(n int64) int64 { return boolWord(n != 0) }), use: writesNone | invisible | needsTryLocks | quiet | comparesNone, gap: noGap, in: anywhere},
		"contract.RWMutexLocked": {run: lockState(func(n int64) int64 { return boolWord(n < 0) }), use: writesNone | invisible | needsTryLocks | quiet | comparesNone, gap: noGap, in: anywhere},
		"contract.Readers":       {run: lockState(func(n int64) int64 { return max(n, 0) }), use: writesNone | invisible | needsTryLocks | quiet | comparesNone, gap: noGap, in: anywhere},
		"contract.Count":         {run: lockState(func(n int64) int64 { return n }), use: writesNone | invisible | needsSyncState | quiet | comparesNone, gap: noGap, in: anywhere},
		"contract.Done":          {run: lockState(func(n int64) int64 { return boolWord(n == 2) }), use: writesNone | invisible | needsSyncState | quiet | comparesNone, gap: noGap, in: anywhere},
		"contract.Waiters":       {run: compute(func(v *executor, a words) int64 { v.act(); return v.waiters(notNil(a[0])) }), use: writesNone | unordered | needsWaiters | invisible | needsSyncState | quiet | comparesNone, gap: noGap, in: anywhere},

		"libmodel.assertionText": {run: compute(func(v *executor, a words) int64 {
			return v.assertionText(a[0])
		}), use: invisible | quiet | computes | comparesNone, gap: noGap, in: anywhere},
		"libmodel.panicNilText": {run: compute(func(v *executor, _ words) int64 {
			return v.str(new(runtime.PanicNilError).Error())
		}), use: invisible | quiet | computes | total | comparesNone, gap: noGap, in: anywhere},
		"libmodel.yield":    {run: blocking((*executor).yieldNamed), gap: noGap, in: modes(parks, runs, runs, runs, runs)},
		"libmodel.condJoin": {run: blocking((*executor).condJoin), use: unordered, gap: noGap, in: modes(runs, runs, refuses, runs, refuses), refusal: "condition operation in read-only check"},
		"libmodel.condPark": {run: blocking((*executor).condPark), use: unordered, gap: noGap, in: modes(parks, parks, parks, blocks, parks)},

		"testing.common.Helper": {run: effect(func(*executor, words) {}), use: invisible | quiet | comparesNone, gap: noGap, in: anywhere},
		"testing.common.Fatal":  {run: fatal("Fatal"), use: asserts | invisible | quiet | comparesNone, gap: noGap, in: anywhere},
		"testing.common.Fatalf": {run: fatal("Fatalf"), use: asserts | invisible | quiet | comparesNone, gap: noGap, in: anywhere},
		"testing.common.Error":  {run: fatal("Error"), use: asserts | invisible | quiet | comparesNone, gap: noGap, in: anywhere},
		"testing.common.Errorf": {run: fatal("Errorf"), use: asserts | invisible | quiet | comparesNone, gap: noGap, in: anywhere},

		"schedtest.Actor.Fatal":  {run: fatal("Fatal"), use: asserts | invisible | comparesNone, gap: noGap, in: anywhere},
		"schedtest.Actor.Fatalf": {run: fatal("Fatalf"), use: asserts | invisible | comparesNone, gap: noGap, in: anywhere},

		"sync.Pool.Put": {run: blocking((*executor).putPool), use: writesFirst | needsPool | needsBacking | invisible | comparesNone, gap: noGap, in: modes(parks, runs, refuses, runs, refuses), refusal: "pool operation in %s"},
		"sync.Pool.Get": {run: (*executor).getPool, use: needsPool | needsBacking | invisible | comparesNone, gap: noGap, code: factoryCode, in: modes(parks, runs, refuses, runs, refuses), refusal: "pool operation in %s"},

		"schedtest.Scenario.Waiters": {run: compute(func(v *executor, a words) int64 {
			if a[1] == 0 {
				panic(search.Misuse("nil condition variable"))
			}
			return v.waiters(a[1])
		}), use: writesNone | unordered | needsWaiters | quiet | comparesNone, gap: noGap, in: anywhere},
		"schedtest.Scenario.Can": {run: compute(func(v *executor, a words) int64 {
			if a[1] == 0 {
				panic(search.Misuse("invalid Can probe"))
			}
			if len(v.mapEdits) != 0 {
				v.publishMaps()
			}
			return boolWord(v.image.can(a[1], v.t.held))
		}), use: writesNone | needsProbes | comparesNone, gap: noGap, code: argumentCode, in: modes(runs, refuses, runs, refuses, asAround), refusal: "invalid Can probe"},

		"sync.WaitGroup.Go":     {run: (*executor).groupGo, use: needsGuard | comparesNone, gap: gapBefore, code: argumentCode, in: modes(runs, runs, fails, fails, fails)},
		"sync.WaitGroup.Add":    {run: effect(func(v *executor, a words) { v.add(a[0], a[1]) }), use: needsGuard | invisible | comparesNone, gap: gapCount, in: modes(runs, runs, fails, runs, fails)},
		"sync.WaitGroup.Done":   {run: effect(func(v *executor, a words) { v.add(notNil(a[0]), -1) }), use: spawnable | needsGuard | deferrable | invisible | comparesNone, gap: gapCount, in: modes(runs, runs, fails, runs, fails)},
		"sync.WaitGroup.Wait":   {run: blocking(func(v *executor, how behavior, a words) bool { return v.guard(how, a[0], "WaitGroup.Wait", groupWait) }), use: needsGuard | invisible | comparesNone, gap: noGap, in: modes(parks, runs, parks, parks, asAround)},
		"sync.Once.Do":          {run: (*executor).once, use: needsGuard | invisible | comparesNone, gap: noGap, code: argumentCode, in: modes(parks, runs, parks, parks, asAround)},
		"sync.RWMutex.RLock":    {run: acquire(directiveRLock, (*executor).lockRead), use: needsGuard | invisible | comparesNone, gap: noGap, in: modes(parks, runs, parks, parks, waits)},
		"sync.RWMutex.Lock":     {run: acquire(directiveLock, (*executor).lockWrite), use: needsGuard | invisible | comparesNone, gap: noGap, in: modes(parks, runs, parks, parks, waits)},
		"sync.RWMutex.RUnlock":  {run: blocking((*executor).unlockRead), use: needsGuard | deferrable | invisible | comparesNone, gap: gapRUnlock, in: modes(runs, runs, fails, runs, skips)},
		"sync.RWMutex.Unlock":   {run: blocking((*executor).unlockWrite), use: needsGuard | deferrable | invisible | comparesNone, gap: gapUnlock, in: modes(runs, runs, fails, runs, skips)},
		"sync.RWMutex.TryLock":  {run: (*executor).tryWrite, use: needsGuard | needsTryLocks | comparesNone, gap: noGap, in: modes(parks, runs, parks, runs, peeks)},
		"sync.RWMutex.TryRLock": {run: tryLock(func(v *executor, addr int64, take bool) bool { return v.tryRWMutex(addr, false, take) }), use: needsGuard | needsTryLocks | comparesNone, gap: noGap, in: modes(parks, runs, parks, runs, peeks)},
		"sync.Mutex.TryLock":    {run: tryLock((*executor).tryMutex), use: needsTryLocks | comparesNone, gap: noGap, in: modes(parks, runs, parks, runs, peeks)},
		"sync.Mutex.Lock":       {run: acquire(directiveLock, (*executor).lock), use: deferrable | invisible | comparesNone, gap: noGap, in: modes(parks, runs, parks, tries, waits)},
		"sync.Mutex.Unlock":     {run: release((*executor).unlock), use: spawnable | deferrable | invisible | comparesNone, gap: gapUnlock, in: modes(runs, runs, fails, runs, skips)},
		// These calls never iterate through a Locker's fields. Wait
		// scans the Locker methods separately through lockerCode.
		"sync.NewCond":        {run: (*executor).newCond, use: writesNone | invisible | quiet | comparesNone | unordered, gap: noGap, in: modes(runs, runs, fails, runs, runs)},
		"sync.Cond.Wait":      {run: (*executor).waitCond, use: invisible | comparesNone | unordered, gap: gapBefore, code: lockerCode, in: modes(parks, parks, refuses, blocks, refuses), refusal: "condition operation in read-only check"},
		"sync.Cond.Broadcast": {run: blocking(func(v *executor, _ behavior, a words) bool { return v.notify(runs, a[0], false) }), use: comparesNone | unordered, gap: gapBefore, in: modes(runs, runs, refuses, runs, refuses), refusal: "condition operation in read-only check"},
		"sync.Cond.Signal":    {run: blocking(func(v *executor, how behavior, a words) bool { return v.notify(how, a[0], true) }), use: comparesNone | unordered, gap: noGap, in: modes(parks, runs, refuses, runs, refuses), refusal: "condition operation in read-only check"},

		"syscall.Errno.Error":     {run: compute(func(v *executor, a words) int64 { return v.str(syscall.Errno(a[0]).Error()) }), use: needsBacking | invisible | quiet | comparesNone, gap: noGap, in: anywhere},
		"syscall.Errno.Is":        {run: compute(func(v *executor, a words) int64 { return boolWord(v.errnoIs(a[0], a[1])) }), use: writesNone | invisible | quiet | comparesAny | describes, gap: noGap, in: anywhere},
		"syscall.Errno.Timeout":   {run: compute(func(v *executor, a words) int64 { return boolWord(syscall.Errno(a[0]).Timeout()) }), use: invisible | quiet | comparesNone, gap: noGap, in: anywhere},
		"syscall.Errno.Temporary": {run: compute(func(v *executor, a words) int64 { return boolWord(syscall.Errno(a[0]).Temporary()) }), use: invisible | quiet | comparesNone, gap: noGap, in: anywhere},

		"slices.Grow":     {run: (*executor).growSlice, use: writesNone | needsBacking | invisible | quiet | comparesNone, gap: noGap, in: modes(runs, runs, fails, runs, runs)},
		"slices.Contains": {run: (*executor).containsElement, use: invisible | quiet | computes | comparesNone | comparesAny | unordered, gap: noGap, in: anywhere},

		"trace.IsEnabled": {run: effect(func(*executor, words) {}), use: needsBacking | invisible | quiet | comparesNone, gap: noGap, in: anywhere},
		"libmodel.newTask": {run: compute(func(v *executor, a words) int64 {
			// A copied Task keeps the identity alive even after End.
			task := v.allocate(1, opaque)
			v.Store(task, task)
			return v.pack(task, boolWord(kindOf(a[0]) == wordBox))
		}), use: writesNone | needsBacking | invisible | quiet | comparesNone, gap: noGap, in: modes(runs, runs, fails, runs, runs)},
		"trace.End": {run: effect(func(_ *executor, a words) { notNil(a[0]) }), use: writesNone | needsBacking | deferrable | invisible | quiet | comparesNone, gap: noGap, in: anywhere},

		"errors.New": {run: compute(func(v *executor, a words) int64 { return v.newError(a[0], false, nil) }), use: writesNone | needsBacking | invisible | quiet | computes | total | describes, gap: noGap, in: modes(runs, runs, fails, runs, runs)},
		"errors.Join": {run: func(v *executor, _ behavior, c *ssa.CallCommon, _ words) (int64, outcome) {
			return v.joinErrors(c.Args), finished
		}, use: writesNone | needsBacking | invisible | quiet | describes, gap: noGap, in: modes(runs, runs, fails, runs, runs)},
		"errors.Unwrap": {run: (*executor).unwrapError, use: writesNone | needsBacking | invisible | describes, gap: noGap, code: methodCode, in: anywhere},
		"errors.Is":     {run: (*executor).isError, use: writesNone | needsBacking | invisible | computesPlain | comparesAny | describes, gap: noGap, code: methodCode, in: anywhere},
		"errors.As":     {run: (*executor).asError, use: writesSecond | needsBacking | invisible | describes, gap: noGap, code: methodCode, in: anywhere},

		"libmodel.customOperand": {run: compute(func(v *executor, a words) int64 { return boolWord(v.customOperand(a[0], byte(a[1]), a[2] != 0)) }), use: writesNone | invisible | quiet, gap: noGap, in: anywhere},
		"libmodel.errorChildren": {run: compute(func(v *executor, a words) int64 { return v.errorChildren(a[0]) }), use: writesNone | invisible | quiet, gap: noGap, in: anywhere},
		"libmodel.asBuiltin": {run: compute(func(v *executor, a words) int64 {
			found, custom := v.asBuiltin(a[0], a[1])
			return v.pack(boolWord(found), boolWord(custom))
		}), use: writesSecond | invisible | quiet, gap: noGap, in: anywhere},
		"libmodel.assignError": {run: compute(func(v *executor, a words) int64 {
			dst, t := v.asTarget(a[1])
			return boolWord(v.assignError(a[0], dst, t))
		}), use: writesSecond | invisible | quiet, gap: noGap, in: anywhere},
		"libmodel.sameError": {run: compute(func(v *executor, a words) int64 { return boolWord(v.sameError(a[0], a[1])) }), use: writesNone | invisible | quiet, gap: noGap, in: anywhere},
		"libmodel.hash":      {run: effect(func(v *executor, a words) { v.hash(a[0]) }), use: writesNone | invisible | quiet, gap: noGap, in: anywhere},
		"libmodel.sprintf": {run: func(v *executor, _ behavior, c *ssa.CallCommon, a words) (int64, outcome) {
			return v.str(v.sprintf(parseFormat(v.text[a[0]], false), c.Args[1], c.Args[2])), finished
		}, use: invisible | computesPlain | total | comparesNone | describes | quiet, gap: noGap, in: anywhere},
		"libmodel.errorf": {run: func(v *executor, _ behavior, c *ssa.CallCommon, a words) (int64, outcome) {
			return v.errorf(parseFormat(v.text[a[0]], true), c.Args[1], c.Args[2]), finished
		}, use: writesNone | needsBacking | invisible | quiet, gap: noGap, in: modes(runs, runs, fails, runs, runs)},

		"fmt.Errorf": {run: func(v *executor, _ behavior, c *ssa.CallCommon, a words) (int64, outcome) {
			plan := parseFormat(v.text[a[0]], true)
			if v.formatsOwn("fmt.Errorf", c, a, plan) {
				return 0, entered
			}
			return v.errorf(plan, c.Args[1], c.Args[1]), finished
		}, use: writesNone | needsBacking | invisible | comparesNone | describes, gap: noGap, code: methodCode, in: modes(runs, runs, fails, runs, runs)},
		"fmt.Sprintf": {run: func(v *executor, _ behavior, c *ssa.CallCommon, a words) (int64, outcome) {
			plan := parseFormat(v.text[a[0]], false)
			if v.formatsOwn("fmt.Sprintf", c, a, plan) {
				return 0, entered
			}
			text := v.sprintf(plan, c.Args[1], c.Args[1])
			return v.str(text), finished
		}, use: invisible | computesPlain | total | comparesNone | describes, gap: noGap, code: methodCode, in: anywhere},
		"fmt.Sprint": {run: func(v *executor, _ behavior, c *ssa.CallCommon, a words) (int64, outcome) {
			if v.customOperands(c.Args[0], nil) {
				v.runCopy("fmt.Sprint", a[0])
				return 0, entered
			}
			return v.str(fmt.Sprint(v.formatArgs(c.Args[0], nil)...)), finished
		}, use: invisible | computesPlain | total | comparesNone | describes, gap: noGap, code: methodCode, in: anywhere},
		"fmt.Sprintln": {run: func(v *executor, _ behavior, c *ssa.CallCommon, a words) (int64, outcome) {
			if v.customOperands(c.Args[0], nil) {
				v.runCopy("fmt.Sprintln", a[0])
				return 0, entered
			}
			return v.str(fmt.Sprintln(v.formatArgs(c.Args[0], nil)...)), finished
		}, use: invisible | computesPlain | total | comparesNone | describes, gap: noGap, code: methodCode, in: anywhere},

		"context.Background":      {run: compute(func(*executor, words) int64 { return backgroundContext }), use: needsBacking | needsGuard | needsContexts | invisible | quiet | comparesNone, gap: noGap, in: anywhere},
		"context.TODO":            {run: compute(func(*executor, words) int64 { return todoContext }), use: needsBacking | needsGuard | needsContexts | invisible | quiet | comparesNone, gap: noGap, in: anywhere},
		"context.WithValue":       {run: compute(func(v *executor, a words) int64 { return v.withValue(a[0], a[1], a[2]) }), use: writesNone | needsBacking | needsGuard | needsContexts | invisible | quiet | comparesNone, gap: noGap, in: modes(runs, runs, fails, runs, runs)},
		"context.WithoutCancel":   {run: compute(func(v *executor, a words) int64 { return v.wrapContext(a[0], 0, 0) }), use: writesNone | needsBacking | needsGuard | needsContexts | invisible | quiet | comparesNone, gap: noGap, in: modes(runs, runs, fails, runs, runs)},
		"context.AfterFunc":       {run: compute(func(v *executor, a words) int64 { return v.afterContext(a[0], a[1]) }), use: writesNone | needsBacking | needsGuard | needsContexts | comparesNone, gap: noGap, code: argumentCode, in: modes(runs, runs, refuses, runs, refuses), refusal: "context.AfterFunc in %s"},
		"context.Cause":           {run: compute(func(v *executor, a words) int64 { return v.contextMethod(a[0], "Cause") }), use: writesNone | needsBacking | needsGuard | needsContexts | invisible | quiet | comparesNone, gap: noGap, code: startedCode, in: anywhere},
		"context.WithCancel":      {run: compute(func(v *executor, a words) int64 { return v.newContext(a[0], noDeadline, 0, 0) }), use: writesNone | needsBacking | needsGuard | needsContexts | invisible | comparesNone, gap: noGap, code: startedCode, in: modes(runs, runs, fails, runs, fails)},
		"context.WithCancelCause": {run: compute(func(v *executor, a words) int64 { return v.newContext(a[0], noDeadline, 0, 0) }), use: writesNone | needsBacking | needsGuard | needsContexts | invisible | comparesNone, gap: noGap, code: startedCode, in: modes(runs, runs, fails, runs, fails)},
		"context.WithTimeout": {run: compute(func(v *executor, a words) int64 {
			return v.newContext(a[0], ownDeadline, v.addTime(timeAt(v.now), a[1]), 0)
		}), use: writesNone | needsBacking | needsGuard | needsContexts | needsClock | comparesNone, gap: noGap, code: startedCode, in: modes(runs, runs, fails, runs, fails)},
		"context.WithTimeoutCause": {run: compute(func(v *executor, a words) int64 {
			return v.newContext(a[0], ownDeadline, v.addTime(timeAt(v.now), a[1]), a[2])
		}), use: writesNone | needsBacking | needsGuard | needsContexts | needsClock | comparesNone, gap: noGap, code: startedCode, in: modes(runs, runs, fails, runs, fails)},
		"context.WithDeadline":      {run: compute(func(v *executor, a words) int64 { return v.newContext(a[0], ownDeadline, a[1], 0) }), use: writesNone | needsBacking | needsGuard | needsContexts | needsClock | comparesNone, gap: noGap, code: startedCode, in: modes(runs, runs, fails, runs, fails)},
		"context.WithDeadlineCause": {run: compute(func(v *executor, a words) int64 { return v.newContext(a[0], ownDeadline, a[1], a[2]) }), use: writesNone | needsBacking | needsGuard | needsContexts | needsClock | comparesNone, gap: noGap, code: startedCode, in: modes(runs, runs, fails, runs, fails)},

		"time.NewTimer":     {run: compute(func(v *executor, a words) int64 { return v.channelTimer("time.NewTimer", a[0]) }), use: needsBacking | needsGuard | needsClock | comparesNone, gap: noGap, in: modes(runs, runs, fails, runs, fails)},
		"time.After":        {run: compute(func(v *executor, a words) int64 { return v.channelTimer("time.After", a[0]) }), use: needsBacking | needsGuard | needsClock | comparesNone, gap: noGap, in: modes(runs, runs, fails, runs, fails)},
		"time.NewTicker":    {run: compute(func(v *executor, a words) int64 { return v.channelTimer("time.NewTicker", a[0]) }), use: needsBacking | needsGuard | needsClock | comparesNone, gap: noGap, in: modes(runs, runs, fails, runs, fails)},
		"time.Tick":         {run: compute(func(v *executor, a words) int64 { return v.channelTimer("time.Tick", a[0]) }), use: needsBacking | needsGuard | needsClock | comparesNone, gap: noGap, in: modes(runs, runs, fails, runs, fails)},
		"time.Ticker.Reset": {run: setClock(func(v *executor, a words) int64 { return v.changeTimer("time.Ticker.Reset", a[0], a[1]) }), use: stopsTimer | needsBacking | needsGuard | needsClock | comparesNone, gap: gapBefore, in: modes(runs, runs, refuses, runs, refuses), refusal: "timer in %s"},
		"time.Ticker.Stop":  {run: setClock(func(v *executor, a words) int64 { return v.changeTimer("time.Ticker.Stop", a[0], a[1]) }), use: stopsTimer | needsBacking | needsGuard | needsClock | deferrable | comparesNone, gap: gapBefore, in: modes(runs, runs, refuses, runs, refuses), refusal: "timer in %s"},
		"time.Sleep":        {run: blocking((*executor).sleep), use: needsClock | invisible | comparesNone, gap: noGap, in: modes(parks, parks, parks, parks, parks)},
		"time.AfterFunc": {run: setClock(func(v *executor, a words) int64 {
			return v.newTimer(timer{callback: cmp.Or(a[1], nilFunc), due: v.deadline(a[0])})
		}), use: needsClock | comparesNone, gap: noGap, code: argumentCode, in: modes(runs, runs, refuses, runs, refuses), refusal: "timer in %s"},
		"time.Now":                   {run: readClock(func(v *executor, now int64, _ words) int64 { return now }), use: quiet | comparesNone, gap: noGap, in: anywhere},
		"time.Since":                 {run: readClock(func(v *executor, now int64, a words) int64 { return v.subTime(now, a[0]) }), use: quiet | comparesNone, gap: noGap, in: anywhere},
		"time.Until":                 {run: readClock(func(v *executor, now int64, a words) int64 { return v.subTime(a[0], now) }), use: quiet | comparesNone, gap: noGap, in: anywhere},
		"time.Time.Before":           {run: compute(func(v *executor, a words) int64 { return boolWord(v.subTime(a[0], a[1]) < 0) }), use: invisible | quiet | computes | total | comparesNone, gap: noGap, in: anywhere},
		"time.Time.After":            {run: compute(func(v *executor, a words) int64 { return boolWord(v.subTime(a[0], a[1]) > 0) }), use: invisible | quiet | computes | total | comparesNone, gap: noGap, in: anywhere},
		"time.Time.Equal":            {run: compute(func(v *executor, a words) int64 { return boolWord(a[0] == a[1]) }), use: invisible | quiet | computes | total | comparesNone, gap: noGap, in: anywhere},
		"time.Time.Compare":          {run: compute(func(v *executor, a words) int64 { return int64(cmp.Compare(v.subTime(a[0], a[1]), 0)) }), use: invisible | quiet | computes | total | comparesNone, gap: noGap, in: anywhere},
		"time.Time.Sub":              {run: compute(func(v *executor, a words) int64 { return v.subTime(a[0], a[1]) }), use: invisible | quiet | computes | total | comparesNone, gap: noGap, in: anywhere},
		"time.Time.Add":              {run: compute(func(v *executor, a words) int64 { return v.addTime(a[0], a[1]) }), use: invisible | quiet | computes | comparesNone, gap: noGap, in: anywhere},
		"time.Duration.Nanoseconds":  {run: compute(func(_ *executor, a words) int64 { return a[0] }), use: invisible | quiet | computes | total | comparesNone, gap: noGap, in: anywhere},
		"time.Duration.Microseconds": {run: compute(func(_ *executor, a words) int64 { return a[0] / 1e3 }), use: invisible | quiet | computes | total | comparesNone, gap: noGap, in: anywhere},
		"time.Duration.Milliseconds": {run: compute(func(_ *executor, a words) int64 { return a[0] / 1e6 }), use: invisible | quiet | computes | total | comparesNone, gap: noGap, in: anywhere},
		"time.Time.IsZero":           {run: compute(func(_ *executor, a words) int64 { return boolWord(a[0] == 0) }), use: invisible | quiet | computes | total | comparesNone, gap: noGap, in: anywhere},
		"time.Timer.Reset":           {run: setClock(func(v *executor, a words) int64 { return v.changeTimer("time.Timer.Reset", a[0], a[1]) }), use: stopsTimer | comparesNone, gap: gapBefore, in: modes(runs, runs, refuses, runs, refuses), refusal: "timer in %s"},
		"time.Timer.Stop":            {run: setClock(func(v *executor, a words) int64 { return v.changeTimer("time.Timer.Stop", a[0], a[1]) }), use: stopsTimer | deferrable | comparesNone, gap: gapBefore, in: modes(runs, runs, refuses, runs, refuses), refusal: "timer in %s"},

		"schedtest.InferLanes": register(effect(func(v *executor, a words) { v.inferLanes(int(a[1]), int(a[2])) })),
		"schedtest.Scratch": register(func(v *executor, _ behavior, c *ssa.CallCommon, _ words) (int64, outcome) {
			v.scratchSlice(c.Args[1])
			return 0, finished
		}),
		"schedtest.Lanes": register(func(v *executor, _ behavior, c *ssa.CallCommon, _ words) (int64, outcome) {
			v.lanes(c.Args)
			return 0, finished
		}),
		"schedtest.Transition": register(effect((*executor).registerTransition)),
		"schedtest.Scenario.Go": register(effect(func(v *executor, a words) {
			v.registerActors(a[1], 1, a[2], false)
		})),
		"schedtest.Scenario.Group": register(effect(func(v *executor, a words) {
			v.registerActors(a[1], a[2], a[3], true)
		})),
		"schedtest.Scenario.Invariant": register(effect((*executor).registerInvariant)),
		"schedtest.Scenario.Predicate": register(effect(func(v *executor, a words) { v.registerPredicate(a) })),
		"schedtest.Scenario.Cover": register(effect(func(v *executor, a words) {
			v.goals = append(v.goals, v.registerPredicate(a))
		})),
		"schedtest.Scenario.Eventually": register(effect(func(v *executor, a words) {
			if v.eventually != 0 || a[1] == 0 {
				panic(search.Misuse("register one eventual condition during setup"))
			}
			v.eventually = a[1]
		})),
		"schedtest.Scenario.LeadsTo": register(effect(func(v *executor, a words) {
			if a[2] == 0 || a[3] == 0 {
				panic(search.Misuse("register response conditions during setup"))
			}
			v.responses = append(v.responses, responseCheck{v.text[a[1]], a[2], a[3]})
		})),
		"schedtest.History.Begin": {run: compute(func(v *executor, a words) int64 { return v.operation(a[:2]) }), use: writesNone | comparesNone, gap: gapBefore, in: modes(runs, runs, fails, runs, fails)},
		"schedtest.History.End":   {run: compute(func(v *executor, a words) int64 { return v.operation(a[:3]) }), use: writesNone | comparesNone, gap: noGap, in: modes(runs, runs, fails, runs, fails)},
		"schedtest.Actor.Index":   {run: compute(func(v *executor, a words) int64 { return v.actorIndex(a[0]) }), use: invisible | quiet | comparesNone, gap: noGap, in: anywhere},
		"schedtest.Actor.Step": {run: func(v *executor, _ behavior, _ *ssa.CallCommon, a words) (int64, outcome) {
			_, out := v.choose(a[0], a[1], 1)
			return 1, out
		}, use: invisible | comparesNone, gap: noGap, in: modes(parks, parks, parks, parks, parks)},
		"schedtest.Actor.Choose": {run: func(v *executor, _ behavior, _ *ssa.CallCommon, a words) (int64, outcome) {
			return v.choose(a[0], a[1], a[2])
		}, use: invisible | comparesNone, gap: noGap, in: modes(parks, parks, parks, parks, parks)},
		"schedtest.Actor.ChooseNamed": {run: func(v *executor, _ behavior, _ *ssa.CallCommon, a words) (int64, outcome) {
			return v.choose(a[0], a[1], v.Len(a[2]))
		}, use: writesNone | invisible | comparesNone, gap: noGap, in: modes(parks, parks, parks, parks, parks)},
	}
	for _, functions := range []map[string]wordOperation{stringFunctions, bitFunctions, floatFunctions} {
		for name, f := range functions {
			use := invisible | quiet | computes | comparesNone | f.use
			intrinsics[name] = &intrinsic{run: compute(f.run), use: use, gap: noGap, in: anywhere}
		}
	}
	basic := []string{"Load", "Store", "Swap", "CompareAndSwap"}
	integer := append(slices.Clone(basic), "Add", "And", "Or")
	for typ, ops := range map[string][]string{
		"Int32": integer, "Uint32": integer, "Int64": integer, "Uint64": integer, "Uintptr": integer,
		"Bool": basic, "Pointer": basic, "Value": basic,
		"Counter": {"Load", "Add"},
	} {
		for _, op := range ops {
			name := "atomic." + op + typ
			in := modes(parks, runs, fails, runs, fails)
			use := deferrable | unordered
			if op == "Load" {
				in = modes(parks, runs, runs, runs, runs)
				use |= writesNone
			} else {
				use |= writesFirst
			}
			if op == "CompareAndSwap" {
				use |= comparesWord
			} else {
				use |= comparesNone // it returns what it read, if anything
			}
			intrinsics[name] = &intrinsic{use: use, gap: noGap, in: in, run: func(v *executor, how behavior, _ *ssa.CallCommon, a words) (int64, outcome) {
				return v.atomic(how, name, a)
			}}
		}
	}
	for name, op := range intrinsics {
		op.name = name
		op.label = name[strings.IndexByte(name, '.')+1:]
		if strings.HasPrefix(name, "contract.") {
			op.label = "contract"
		}
	}
}

// compute makes the handler of an operation that always has a result.
func compute(f wordFunc) handler {
	return func(v *executor, _ behavior, _ *ssa.CallCommon, a words) (int64, outcome) { return f(v, a), finished }
}

// blocking makes the handler of an operation without a result that reports
// whether the actor parked.
func blocking(f func(*executor, behavior, words) bool) handler {
	return func(v *executor, how behavior, _ *ssa.CallCommon, a words) (int64, outcome) {
		if f(v, how, a) {
			return 0, stopped
		}
		return 0, finished
	}
}

// effect makes the handler of an operation that never waits and has no result.
func effect(f func(*executor, words)) handler {
	return func(v *executor, _ behavior, _ *ssa.CallCommon, a words) (int64, outcome) {
		f(v, a)
		return 0, finished
	}
}

// ownsLock makes the handler of a check for a lock of the current actor. entry
// turns the address into what thread.held keeps for the lock.
func ownsLock(entry func(int64) int64) handler {
	return compute(func(v *executor, a words) int64 {
		v.act()
		return boolWord(slices.Contains(v.ownLocks(), entry(notNil(a[0]))))
	})
}

// lockState makes the handler of a contract function that reads the word of a
// synchronization object.
func lockState(read func(int64) int64) handler {
	return compute(func(v *executor, a words) int64 {
		v.act()
		return read(v.Load(a[0]))
	})
}

// acquire makes the handler of Lock or RLock. In a contract it waits like an
// actor with the given variants.
func acquire(variants int, lock func(*executor, behavior, int64) bool) handler {
	return blocking(func(v *executor, how behavior, a words) bool {
		addr := notNil(a[0])
		if how == waits {
			return v.waitLock(addr, variants)
		}
		return lock(v, how, addr)
	})
}

// release makes the handler of Mutex.Unlock.
func release(unlock func(*executor, int64)) handler {
	return func(v *executor, how behavior, _ *ssa.CallCommon, a words) (int64, outcome) {
		if addr := notNil(a[0]); how != skips {
			unlock(v, addr)
		}
		return 0, finished
	}
}

// tryLock makes the handler of a TryLock. try takes the lock only if take is
// set.
func tryLock(try func(v *executor, addr int64, take bool) bool) handler {
	return func(v *executor, how behavior, _ *ssa.CallCommon, a words) (int64, outcome) {
		if how == parks && v.park("try lock", 1) {
			return 0, stopped
		}
		return boolWord(try(v, a[0], how != peeks)), finished
	}
}

// readClock makes the handler of an operation on the current time.
func readClock(f func(v *executor, now int64, a words) int64) handler {
	return compute(func(v *executor, a words) int64 {
		if v.tracking != nil {
			v.tracking.Read |= clockBit
		}
		return f(v, timeAt(v.now), a)
	})
}

// setClock makes the handler of an operation that changes when a timer fires.
func setClock(f func(*executor, words) int64) handler {
	return compute(func(v *executor, a words) int64 {
		if v.tracking != nil {
			v.tracking.Write |= clockBit
		}
		return f(v, a)
	})
}

// fatal makes the handler of an assertion that fails, named like the method.
// Error and Errorf stop the actor like Fatal. The path ends at the first
// failure either way, so later output would not show.
func fatal(name string) handler {
	return func(v *executor, _ behavior, c *ssa.CallCommon, _ words) (int64, outcome) {
		msg := v.assertionMessage(name, c.Args)
		if v.projectedPanic != nil {
			*v.projectedPanic = projectedAssertion(msg)
		}
		v.failure = fmt.Sprintf("%s: %s", v.t.site(), msg)
		v.violation = true
		return 0, stopped
	}
}

// rejected fails the path at a function that ModelConfig.Reject names.
var rejected = &intrinsic{name: "reject", in: anywhere, run: func(v *executor, _ behavior, c *ssa.CallCommon, _ words) (int64, outcome) {
	v.failure = fmt.Sprintf("%s: unexpected call to %s", v.t.site(), v.reject[c.StaticCallee()])
	v.violation = true
	return 0, stopped
}}

// intrinsicOf returns the operation that the model runs instead of fn, or nil.
func intrinsicOf(fn *ssa.Function) *intrinsic { return intrinsics[intrinsicName(fn)] }

// operationOf is intrinsicOf for a call, and also knows the operations that
// have no function of their own. The stop function of context.AfterFunc is
// known only when it runs, see stopFunc.
func operationOf(c *ssa.CallCommon) *intrinsic {
	if b, ok := c.Value.(*ssa.Builtin); ok && b.Name() == "close" {
		return intrinsics["close"]
	}
	if cancelFunc(c.Value.Type()) {
		return intrinsics["context.cancel"]
	}
	return intrinsicOf(c.StaticCallee())
}

// intrinsicName spells a recognized Go function the way the model names
// its operations, whether or not the model implements it.
func intrinsicName(fn *ssa.Function) string {
	if fn == nil {
		return ""
	}
	base := cmp.Or(fn.Origin(), fn)
	// Methods on aliases such as Scenario may come from an indirect
	// import with no SSA package. The object still names the receiver.
	if obj := base.Object(); obj != nil && obj.Pkg() != nil && obj.Pkg().Path() == gosource.NativePath {
		if recv := base.Signature.Recv(); recv != nil {
			if ptr, ok := recv.Type().(*types.Pointer); ok {
				switch special(ptr.Elem()) {
				case gosource.NativePath + ".Actor":
					return "schedtest.Actor." + obj.Name()
				case gosource.NativePath + ".Scenario":
					return "schedtest.Scenario." + obj.Name()
				}
			}
		}
	}
	if base.Pkg != nil {
		switch base.Pkg.Pkg.Path() {
		case "github.com/loov/schedtest":
			if recv := base.Signature.Recv(); recv != nil {
				if ptr, ok := recv.Type().(*types.Pointer); ok && isSpecial(ptr.Elem(), "github.com/loov/schedtest", "History") {
					return "schedtest.History." + base.Name()
				}
			} else {
				switch base.Name() {
				case "Lanes", "Scratch", "InferLanes", "Transition":
					return "schedtest." + base.Name()
				}
			}
		case "slices":
			switch base.Name() {
			case "Grow":
				return "slices.Grow"
			case "Contains":
				if t, ok := fn.Signature.Params().At(1).Type().Underlying().(*types.Basic); ok && t.Info()&(types.IsBoolean|types.IsInteger|types.IsString) != 0 {
					return "slices.Contains"
				}
			}
		case "sync/atomic":
			return atomicName(base)
		case "sync":
			if name := counterName(fn); name != "" {
				return name
			}
		}
	}
	// The lock state stubs are generic, and their instances have no package.
	if fn.Signature.Recv() == nil {
		if op := contract.Operations[base.Name()]; op != "" && contractFunc(base) {
			return "contract." + op
		}
	}
	if fn.Pkg == nil {
		return ""
	}
	pkg := fn.Pkg.Pkg.Path()
	if pkg == libModelPath {
		switch fn.Name() {
		case "assertionText", "panicNilText", "newTask", "yield", "condJoin", "condPark", "errorChildren", "asBuiltin", "assignError", "sameError", "errorf", "sprintf", "hash", "customOperand":
			return "libmodel." + fn.Name()
		}
	}
	if pkg == "runtime/trace" {
		switch fn.Name() {
		case "IsEnabled":
			return "trace." + fn.Name()
		case "End":
			if recv := fn.Signature.Recv(); recv != nil {
				if ptr, ok := types.Unalias(recv.Type()).(*types.Pointer); ok && isSpecial(ptr.Elem(), "runtime/trace", "Task") {
					return "trace.End"
				}
			}
		}
	}
	if pkg == "syscall" && fn.Signature.Recv() != nil && isSpecial(fn.Signature.Recv().Type(), "syscall", "Errno") {
		return "syscall.Errno." + fn.Name()
	}
	if (pkg == "strings" || pkg == "strconv" || pkg == "unicode" || pkg == "unicode/utf8") && fn.Signature.Recv() == nil && stringFunctions[pkg+"."+fn.Name()].run != nil {
		return pkg + "." + fn.Name()
	}
	if pkg == "errors" && (fn.Name() == "As" || fn.Name() == "New" || fn.Name() == "Join" || fn.Name() == "Is" || fn.Name() == "Unwrap") || pkg == "fmt" && (fn.Name() == "Errorf" || fn.Name() == "Sprintf" || fn.Name() == "Sprint" || fn.Name() == "Sprintln") {
		return pkg + "." + fn.Name()
	}
	if pkg == "math" && fn.Signature.Recv() == nil && floatFunctions["math."+fn.Name()].run != nil {
		return "math." + fn.Name()
	}
	if pkg == "math/bits" && bitFunctions["bits."+fn.Name()].run != nil {
		return "bits." + fn.Name()
	}
	if pkg == "runtime" && (fn.Name() == "Gosched" || fn.Name() == "Goexit") {
		return "runtime." + fn.Name()
	}
	if pkg != "context" && pkg != "testing" && pkg != "sync" && pkg != "time" && pkg != "github.com/loov/schedtest" {
		return ""
	}
	if pkg == "github.com/loov/schedtest" {
		pkg = "schedtest"
	}
	if recv := fn.Signature.Recv(); recv != nil {
		t := recv.Type()
		if ptr, ok := t.(*types.Pointer); ok {
			t = ptr.Elem()
		}
		pkg += "." + t.(*types.Named).Obj().Name()
	}
	if strings.HasPrefix(pkg, "schedtest") && pkg != "schedtest.Scenario" && pkg != "schedtest.Actor" && pkg != "schedtest.History" {
		return ""
	}
	return pkg + "." + fn.Name()
}
