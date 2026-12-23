package schedtest

import (
	"cmp"
	"fmt"
	"go/types"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/loov/schedtest/internal/contract"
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
	dropped    // a defer statement drops it, because it does nothing
	// asserts marks a call that fails the current actor through testing.T or
	// Actor.
	asserts
	// registers marks a call that changes the scenario, which only setup
	// can do.
	registers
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

// intrinsic describes an operation that the model runs itself instead of
// interpreting a function.
type intrinsic struct {
	name string // its key in intrinsics
	// run executes the operation. The call is nil for a deferred one, whose
	// operands were evaluated earlier.
	run handler
	use intrinsicUse
	gap gapRule // the start of a contract gets its own, see operands
	// label is the gate of an actor that stopped in the gap.
	label string
}

type handler func(v *Executor, c *ssa.CallCommon, a words) (int64, outcome)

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

// is reports whether op is the operation of that name. A nil op is a call of a
// function that the model interprets.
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
// Analysis interprets or rejects every other call at load.
//
// The first three are not library functions: the close builtin, a call of
// a context's cancel function and a call of the function that
// context.AfterFunc returns.
var intrinsics map[string]*intrinsic

// The handlers reach code that looks up an operation, so an initializer in the
// declaration would be a cycle.
func init() {
	intrinsics = map[string]*intrinsic{
		"close": {run: effect(func(v *Executor, a words) { v.closeChannel(a[0]) }), use: deferrable | spawnable | invisible, gap: gapBefore},

		"context.cancel": {run: effect(func(v *Executor, a words) { v.cancel(a[0], a[1]) }), use: deferrable | spawnable | invisible | takesCallee, gap: gapBefore},
		"context.stop":   {run: compute(func(v *Executor, a words) int64 { return v.stopContext(a[0]) }), use: deferrable | spawnable | takesCallee, gap: gapBefore},

		"runtime.Gosched": {run: blocking((*Executor).gosched), use: invisible, gap: noGap},
		"runtime.Goexit":  {run: (*Executor).goexit, use: invisible, gap: noGap},

		"contract.check":         {run: (*Executor).checkContract, use: invisible | quiet, gap: noGap},
		"contract.unwinding":     {run: compute(func(v *Executor, _ words) int64 { return boolWord(v.unwinding()) }), use: invisible | quiet, gap: noGap},
		"contract.begin":         {run: compute(func(v *Executor, a words) int64 { return boolWord(v.beginContract(a[0] != 0)) }), use: invisible | quiet, gap: noGap},
		"contract.end":           {run: effect(func(v *Executor, _ words) { v.leaveContract() }), use: invisible | quiet, gap: noGap},
		"contract.snapshotBegin": {run: (*Executor).beginSnapshot, use: invisible | quiet, gap: noGap},
		"contract.snapshotEnd":   {run: effect(func(v *Executor, _ words) { v.leaveContract() }), use: invisible | quiet, gap: noGap},
		"contract.Held":          {run: ownsLock("Held", func(addr int64) int64 { return addr }), use: needsHolders | invisible | quiet, gap: noGap},
		"contract.RHeld":         {run: ownsLock("RHeld", func(addr int64) int64 { return -addr }), use: needsHolders | invisible | quiet, gap: noGap},
		"contract.MutexLocked":   {run: lockState(func(n int64) int64 { return boolWord(n != 0) }), use: invisible | needsTryLocks | quiet, gap: noGap},
		"contract.RWMutexLocked": {run: lockState(func(n int64) int64 { return boolWord(n < 0) }), use: invisible | needsTryLocks | quiet, gap: noGap},
		"contract.Readers":       {run: lockState(func(n int64) int64 { return max(n, 0) }), use: invisible | needsTryLocks | quiet, gap: noGap},
		"contract.Count":         {run: lockState(func(n int64) int64 { return n }), use: invisible | needsSyncState | quiet, gap: noGap},
		"contract.Done":          {run: lockState(func(n int64) int64 { return boolWord(n == 2) }), use: invisible | needsSyncState | quiet, gap: noGap},
		"contract.Waiters":       {run: compute(func(v *Executor, a words) int64 { v.act(); return v.waiters(notNil(a[0])) }), use: needsWaiters | invisible | needsSyncState | quiet, gap: noGap},

		"libmodel.yield":    {run: blocking((*Executor).yieldNamed), gap: noGap},
		"libmodel.condJoin": {run: blocking((*Executor).condJoin), gap: noGap},
		"libmodel.condPark": {run: blocking((*Executor).condPark), gap: noGap},

		"testing.common.Helper": {run: effect(func(*Executor, words) {}), use: invisible | quiet, gap: noGap},
		"testing.common.Fatal":  {run: fatal("Fatal"), use: asserts | invisible | quiet, gap: noGap},
		"testing.common.Fatalf": {run: fatal("Fatalf"), use: asserts | invisible | quiet, gap: noGap},
		"testing.common.Error":  {run: fatal("Error"), use: asserts | invisible | quiet, gap: noGap},
		"testing.common.Errorf": {run: fatal("Errorf"), use: asserts | invisible | quiet, gap: noGap},

		"schedtest.Actor.Fatal":  {run: fatal("Fatal"), use: asserts | invisible, gap: noGap},
		"schedtest.Actor.Fatalf": {run: fatal("Fatalf"), use: asserts | invisible, gap: noGap},

		"sync.Pool.Put": {run: blocking((*Executor).putPool), use: needsPool | needsBacking | invisible, gap: noGap},
		"sync.Pool.Get": {run: (*Executor).getPool, use: needsPool | needsBacking | invisible, gap: noGap},

		"schedtest.Scenario.Waiters": {run: compute(func(v *Executor, a words) int64 {
			if a[1] == 0 {
				panic("nil condition variable")
			}
			return v.waiters(a[1])
		}), use: needsWaiters | quiet, gap: noGap},
		"schedtest.Scenario.Can": {run: compute(func(v *Executor, a words) int64 {
			if v.setup || v.probe || a[1] == 0 {
				panic("invalid Can probe")
			}
			return boolWord(v.image.can(a[1]))
		}), use: needsProbes, gap: noGap},

		"sync.WaitGroup.Go":     {run: (*Executor).groupGo, use: needsGuard, gap: gapBefore},
		"sync.WaitGroup.Add":    {run: effect(func(v *Executor, a words) { v.add(a[0], a[1]) }), use: needsGuard | invisible, gap: gapCount},
		"sync.WaitGroup.Done":   {run: effect(func(v *Executor, a words) { v.add(notNil(a[0]), -1) }), use: spawnable | needsGuard | deferrable | invisible, gap: gapCount},
		"sync.WaitGroup.Wait":   {run: blocking(func(v *Executor, a words) bool { return v.guard(a[0], "WaitGroup.Wait", groupWait) }), use: needsGuard | invisible, gap: noGap},
		"sync.Once.Do":          {run: (*Executor).once, use: needsGuard | invisible, gap: noGap},
		"sync.RWMutex.RLock":    {run: blocking((*Executor).readLock), use: needsGuard | invisible, gap: noGap},
		"sync.RWMutex.Lock":     {run: blocking((*Executor).writeLock), use: needsGuard | invisible, gap: noGap},
		"sync.RWMutex.RUnlock":  {run: effect(func(v *Executor, a words) { v.unlockRW(a[0], false) }), use: needsGuard | deferrable | invisible, gap: gapRUnlock},
		"sync.RWMutex.Unlock":   {run: effect(func(v *Executor, a words) { v.unlockRW(a[0], true) }), use: needsGuard | deferrable | invisible, gap: gapUnlock},
		"sync.RWMutex.TryLock":  {run: tryLock(func(v *Executor, addr int64) bool { return v.tryRWMutex(addr, true) }), use: needsGuard | needsTryLocks, gap: noGap},
		"sync.RWMutex.TryRLock": {run: tryLock(func(v *Executor, addr int64) bool { return v.tryRWMutex(addr, false) }), use: needsGuard | needsTryLocks, gap: noGap},
		"sync.Mutex.TryLock":    {run: tryLock((*Executor).tryMutex), use: needsTryLocks, gap: noGap},
		"sync.Mutex.Lock":       {run: blocking(func(v *Executor, a words) bool { return v.lock(a[0]) }), use: deferrable | invisible, gap: noGap},
		"sync.Mutex.Unlock":     {run: effect(func(v *Executor, a words) { v.unlock(a[0]) }), use: spawnable | deferrable | invisible, gap: gapUnlock},
		"sync.NewCond":          {run: (*Executor).newCond, use: invisible | quiet, gap: noGap},
		"sync.Cond.Wait":        {run: (*Executor).waitCond, use: invisible, gap: gapBefore},
		"sync.Cond.Broadcast":   {run: blocking(func(v *Executor, a words) bool { return v.notify(a[0], false) }), gap: gapBefore},
		"sync.Cond.Signal":      {run: blocking(func(v *Executor, a words) bool { return v.notify(a[0], true) }), gap: noGap},

		"syscall.Errno.Error": {run: compute(func(v *Executor, a words) int64 { return v.str(syscall.Errno(a[0]).Error()) }), use: needsBacking | invisible | quiet, gap: noGap},

		"slices.Grow":     {run: (*Executor).growSlice, use: needsBacking | invisible | quiet, gap: noGap},
		"slices.Contains": {run: (*Executor).containsElement, use: invisible | quiet, gap: noGap},

		"strconv.Itoa":       {run: compute(func(v *Executor, a words) int64 { return v.str(strconv.Itoa(int(a[0]))) }), use: invisible | quiet, gap: noGap},
		"strconv.FormatBool": {run: compute(func(v *Executor, a words) int64 { return v.str(strconv.FormatBool(a[0] != 0)) }), use: invisible | quiet, gap: noGap},

		"trace.IsEnabled": {run: effect(func(*Executor, words) {}), use: needsBacking | invisible | quiet, gap: noGap},
		"trace.NewTask":   {run: compute(func(v *Executor, a words) int64 { return v.pack(a[0], v.allocate(1, types.Typ[types.Byte])) }), use: needsBacking | invisible | quiet, gap: noGap},
		"trace.End":       {run: effect(func(*Executor, words) {}), use: dropped | needsBacking | deferrable | invisible | quiet, gap: noGap},

		"errors.New": {run: compute(func(v *Executor, a words) int64 { return v.newError(a[0], false, nil) }), use: needsBacking | invisible | quiet, gap: noGap},
		"errors.Join": {run: func(v *Executor, c *ssa.CallCommon, _ words) (int64, outcome) {
			return v.joinErrors(c.Args), finished
		}, use: needsBacking | invisible | quiet, gap: noGap},
		"errors.Unwrap": {run: (*Executor).unwrapError, use: needsBacking | invisible, gap: noGap},
		"errors.Is":     {run: (*Executor).isError, use: needsBacking | invisible, gap: noGap},
		"errors.As":     {run: (*Executor).asError, use: needsBacking | invisible, gap: noGap},

		"libmodel.errorChildren": {run: compute(func(v *Executor, a words) int64 { return v.errorChildren(a[0]) }), use: invisible | quiet, gap: noGap},
		"libmodel.assignError": {run: compute(func(v *Executor, a words) int64 {
			dst, t := v.asTarget(a[1])
			return boolWord(v.assignError(a[0], dst, t))
		}), use: invisible | quiet, gap: noGap},
		"libmodel.sameError": {run: compute(func(v *Executor, a words) int64 { return boolWord(v.sameError(a[0], a[1])) }), use: invisible | quiet, gap: noGap},
		"libmodel.hash":      {run: effect(func(v *Executor, a words) { v.hash(a[0]) }), use: invisible | quiet, gap: noGap},
		"libmodel.errorf": {run: func(v *Executor, c *ssa.CallCommon, a words) (int64, outcome) {
			return v.errorf(a[0], c.Args[1], c.Args[2]), finished
		}, use: needsBacking | invisible | quiet, gap: noGap},

		"fmt.Errorf": {run: func(v *Executor, c *ssa.CallCommon, a words) (int64, outcome) {
			if v.formatsOwn("fmt.Errorf", c, a) {
				return 0, entered
			}
			return v.errorf(a[0], c.Args[1], c.Args[1]), finished
		}, use: needsBacking | invisible, gap: noGap},
		"fmt.Sprintf": {run: func(v *Executor, c *ssa.CallCommon, a words) (int64, outcome) {
			if v.formatsOwn("fmt.Sprintf", c, a) {
				return 0, entered
			}
			text, _ := v.sprintf(v.text[a[0]], c.Args[1], false)
			return v.str(text), finished
		}, use: invisible, gap: noGap},
		"fmt.Sprint": {run: func(v *Executor, c *ssa.CallCommon, _ words) (int64, outcome) {
			return v.str(fmt.Sprint(v.formatArgs(c.Args[0])...)), finished
		}, use: invisible | quiet, gap: noGap},
		"fmt.Sprintln": {run: func(v *Executor, c *ssa.CallCommon, a words) (int64, outcome) {
			if v.customOperands(c.Args[0], nil) {
				v.runCopy("fmt.Sprintln", a[0])
				return 0, entered
			}
			return v.str(fmt.Sprintln(v.formatArgs(c.Args[0])...)), finished
		}, use: invisible, gap: noGap},

		"context.Background":        {run: compute(func(*Executor, words) int64 { return backgroundContext }), use: needsBacking | needsGuard | needsContexts | invisible | quiet, gap: noGap},
		"context.TODO":              {run: compute(func(*Executor, words) int64 { return todoContext }), use: needsBacking | needsGuard | needsContexts | invisible | quiet, gap: noGap},
		"context.WithValue":         {run: compute(func(v *Executor, a words) int64 { return v.withValue(a[0], a[1], a[2]) }), use: needsBacking | needsGuard | needsContexts | invisible | quiet, gap: noGap},
		"context.WithoutCancel":     {run: compute(func(v *Executor, a words) int64 { return v.wrapContext(a[0], 0, 0) }), use: needsBacking | needsGuard | needsContexts | invisible | quiet, gap: noGap},
		"context.AfterFunc":         {run: compute(func(v *Executor, a words) int64 { return v.afterContext(a[0], a[1]) }), use: needsBacking | needsGuard | needsContexts, gap: noGap},
		"context.Cause":             {run: compute(func(v *Executor, a words) int64 { return v.contextMethod(a[0], "Cause") }), use: needsBacking | needsGuard | needsContexts | invisible | quiet, gap: noGap},
		"context.WithCancel":        {run: compute(func(v *Executor, a words) int64 { return v.newContext(a[0], 0, 0) }), use: needsBacking | needsGuard | needsContexts | invisible, gap: noGap},
		"context.WithCancelCause":   {run: compute(func(v *Executor, a words) int64 { return v.newContext(a[0], 0, 0) }), use: needsBacking | needsGuard | needsContexts | invisible, gap: noGap},
		"context.WithTimeout":       {run: compute(func(v *Executor, a words) int64 { return v.newContext(a[0], timeAt(v.deadline(a[1])), 0) }), use: needsBacking | needsGuard | needsContexts | needsClock, gap: noGap},
		"context.WithTimeoutCause":  {run: compute(func(v *Executor, a words) int64 { return v.newContext(a[0], timeAt(v.deadline(a[1])), a[2]) }), use: needsBacking | needsGuard | needsContexts | needsClock, gap: noGap},
		"context.WithDeadline":      {run: compute(func(v *Executor, a words) int64 { return v.newContext(a[0], contextDeadline(a[1]), 0) }), use: needsBacking | needsGuard | needsContexts | needsClock, gap: noGap},
		"context.WithDeadlineCause": {run: compute(func(v *Executor, a words) int64 { return v.newContext(a[0], contextDeadline(a[1]), a[2]) }), use: needsBacking | needsGuard | needsContexts | needsClock, gap: noGap},

		"time.NewTimer":     {run: compute(func(v *Executor, a words) int64 { return v.channelTimer("time.NewTimer", a[0]) }), use: needsBacking | needsGuard | needsClock, gap: noGap},
		"time.After":        {run: compute(func(v *Executor, a words) int64 { return v.channelTimer("time.After", a[0]) }), use: needsBacking | needsGuard | needsClock, gap: noGap},
		"time.NewTicker":    {run: compute(func(v *Executor, a words) int64 { return v.channelTimer("time.NewTicker", a[0]) }), use: needsBacking | needsGuard | needsClock, gap: noGap},
		"time.Tick":         {run: compute(func(v *Executor, a words) int64 { return v.channelTimer("time.Tick", a[0]) }), use: needsBacking | needsGuard | needsClock, gap: noGap},
		"time.Ticker.Reset": {run: setClock(func(v *Executor, a words) int64 { return v.changeTimer("time.Ticker.Reset", a[0], a[1]) }), use: needsBacking | needsGuard | needsClock, gap: gapBefore},
		"time.Ticker.Stop":  {run: setClock(func(v *Executor, a words) int64 { return v.changeTimer("time.Ticker.Stop", a[0], a[1]) }), use: needsBacking | needsGuard | needsClock | deferrable, gap: gapBefore},
		"time.Sleep":        {run: blocking((*Executor).sleep), use: needsClock | invisible, gap: noGap},
		"time.AfterFunc": {run: setClock(func(v *Executor, a words) int64 {
			return v.newTimer(timer{callback: cmp.Or(a[1], nilFunc), due: v.deadline(a[0])})
		}), use: needsClock, gap: noGap},
		"time.Now":                   {run: readClock(func(now int64, _ words) int64 { return now }), use: quiet, gap: noGap},
		"time.Since":                 {run: readClock(func(now int64, a words) int64 { return subTime(now, a[0]) }), use: quiet, gap: noGap},
		"time.Until":                 {run: readClock(func(now int64, a words) int64 { return subTime(a[0], now) }), use: quiet, gap: noGap},
		"time.Time.Before":           {run: compute(func(_ *Executor, a words) int64 { return boolWord(a[0] < a[1]) }), use: invisible | quiet, gap: noGap},
		"time.Time.After":            {run: compute(func(_ *Executor, a words) int64 { return boolWord(a[0] > a[1]) }), use: invisible | quiet, gap: noGap},
		"time.Time.Equal":            {run: compute(func(_ *Executor, a words) int64 { return boolWord(a[0] == a[1]) }), use: invisible | quiet, gap: noGap},
		"time.Time.Compare":          {run: compute(func(_ *Executor, a words) int64 { return int64(cmp.Compare(a[0], a[1])) }), use: invisible | quiet, gap: noGap},
		"time.Time.Sub":              {run: compute(func(_ *Executor, a words) int64 { return subTime(a[0], a[1]) }), use: invisible | quiet, gap: noGap},
		"time.Time.Add":              {run: compute(func(_ *Executor, a words) int64 { return addTime(a[0], a[1]) }), use: invisible | quiet, gap: noGap},
		"time.Duration.Nanoseconds":  {run: compute(func(_ *Executor, a words) int64 { return a[0] }), use: invisible | quiet, gap: noGap},
		"time.Duration.Microseconds": {run: compute(func(_ *Executor, a words) int64 { return a[0] / 1e3 }), use: invisible | quiet, gap: noGap},
		"time.Duration.Milliseconds": {run: compute(func(_ *Executor, a words) int64 { return a[0] / 1e6 }), use: invisible | quiet, gap: noGap},
		"time.Time.IsZero":           {run: compute(func(_ *Executor, a words) int64 { return boolWord(a[0] == 0) }), use: invisible | quiet, gap: noGap},
		"time.Timer.Reset":           {run: setClock(func(v *Executor, a words) int64 { return v.changeTimer("time.Timer.Reset", a[0], a[1]) }), gap: gapBefore},
		"time.Timer.Stop":            {run: setClock(func(v *Executor, a words) int64 { return v.changeTimer("time.Timer.Stop", a[0], a[1]) }), use: deferrable, gap: gapBefore},

		"schedtest.InferLanes": {run: effect(func(v *Executor, a words) { v.inferLanes(int(a[1]), int(a[2])) }), use: registers, gap: noGap},
		"schedtest.Scratch": {run: func(v *Executor, c *ssa.CallCommon, _ words) (int64, outcome) {
			v.scratchSlice(c.Args[1])
			return 0, finished
		}, use: registers, gap: noGap},
		"schedtest.Lanes": {run: func(v *Executor, c *ssa.CallCommon, _ words) (int64, outcome) {
			v.lanes(c.Args)
			return 0, finished
		}, use: registers, gap: noGap},
		"schedtest.Transition": {run: effect((*Executor).registerTransition), use: registers, gap: noGap},
		"schedtest.Scenario.Go": {run: effect(func(v *Executor, a words) {
			v.registerActors(a[1], 1, a[2], false)
		}), use: registers, gap: noGap},
		"schedtest.Scenario.Group": {run: effect(func(v *Executor, a words) {
			v.registerActors(a[1], a[2], a[3], true)
		}), use: registers, gap: noGap},
		"schedtest.Scenario.Invariant": {run: effect((*Executor).registerInvariant), use: registers, gap: noGap},
		"schedtest.Scenario.Predicate": {run: effect(func(v *Executor, a words) { v.registerPredicate(a) }), use: registers, gap: noGap},
		"schedtest.Scenario.Cover": {run: effect(func(v *Executor, a words) {
			v.goals = append(v.goals, v.registerPredicate(a))
		}), use: registers, gap: noGap},
		"schedtest.Scenario.Eventually": {run: effect(func(v *Executor, a words) {
			if !v.setup || v.eventually != 0 || a[1] == 0 {
				panic("register one eventual condition during setup")
			}
			v.eventually = a[1]
		}), use: registers, gap: noGap},
		"schedtest.Scenario.LeadsTo": {run: effect(func(v *Executor, a words) {
			if !v.setup || a[2] == 0 || a[3] == 0 {
				panic("register response conditions during setup")
			}
			v.responses = append(v.responses, responseCheck{v.text[a[1]], a[2], a[3]})
		}), use: registers, gap: noGap},
		"schedtest.History.Begin": {run: compute(func(v *Executor, a words) int64 { return v.operation(a[:2]) }), gap: gapBefore},
		"schedtest.History.End":   {run: compute(func(v *Executor, a words) int64 { return v.operation(a[:3]) }), gap: noGap},
		"schedtest.Actor.Index":   {run: compute(func(_ *Executor, a words) int64 { return a[0] - 1 }), use: invisible | quiet, gap: noGap},
		"schedtest.Actor.Step": {run: func(v *Executor, _ *ssa.CallCommon, a words) (int64, outcome) {
			_, out := v.choose(a[1], 1)
			return 1, out
		}, use: invisible, gap: noGap},
		"schedtest.Actor.Choose": {run: func(v *Executor, _ *ssa.CallCommon, a words) (int64, outcome) { return v.choose(a[1], a[2]) }, use: invisible, gap: noGap},
		"schedtest.Actor.ChooseNamed": {run: func(v *Executor, c *ssa.CallCommon, a words) (int64, outcome) {
			_, n, _, _ := v.slice(c.Args[2])
			return v.choose(a[1], n)
		}, use: invisible, gap: noGap},
	}
	for _, functions := range []map[string]wordFunc{stringFunctions, bitFunctions} {
		for name, f := range functions {
			intrinsics[name] = &intrinsic{run: compute(f), use: invisible | quiet, gap: noGap}
		}
	}
	for _, op := range []string{"Load", "Store", "Swap", "CompareAndSwap", "Add", "And", "Or"} {
		for _, typ := range []string{"Int32", "Uint32", "Int64", "Uint64", "Uintptr", "Bool", "Pointer", "Value", "Counter"} {
			name := "atomic." + op + typ
			intrinsics[name] = &intrinsic{use: deferrable, gap: noGap, run: func(v *Executor, _ *ssa.CallCommon, a words) (int64, outcome) {
				return v.atomic(name, a)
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
	return func(v *Executor, _ *ssa.CallCommon, a words) (int64, outcome) { return f(v, a), finished }
}

// blocking makes the handler of an operation without a result that reports
// whether the actor parked.
func blocking(f func(*Executor, words) bool) handler {
	return func(v *Executor, _ *ssa.CallCommon, a words) (int64, outcome) {
		if f(v, a) {
			return 0, stopped
		}
		return 0, finished
	}
}

// effect makes the handler of an operation that never waits and has no result.
func effect(f func(*Executor, words)) handler {
	return func(v *Executor, _ *ssa.CallCommon, a words) (int64, outcome) {
		f(v, a)
		return 0, finished
	}
}

// ownsLock makes the handler of a check for a lock of the current actor. entry
// turns the address into what thread.held keeps for the lock.
func ownsLock(name string, entry func(int64) int64) handler {
	return compute(func(v *Executor, a words) int64 {
		v.act()
		if v.check && v.contract == 0 {
			// The invariant can get here through the contract of a helper.
			panic("an invariant has no current actor to ask " + name + " about")
		}
		return boolWord(slices.Contains(v.ownLocks(), entry(notNil(a[0]))))
	})
}

// lockState makes the handler of a contract function that reads the word of a
// synchronization object.
func lockState(read func(int64) int64) handler {
	return compute(func(v *Executor, a words) int64 {
		v.act()
		return read(v.Load(a[0]))
	})
}

// tryLock makes the handler of a TryLock.
func tryLock(try func(*Executor, int64) bool) handler {
	return func(v *Executor, _ *ssa.CallCommon, a words) (int64, outcome) {
		if !v.setup && !v.probe && v.contract == 0 && v.park("try lock", 1) {
			return 0, stopped
		}
		return boolWord(try(v, a[0])), finished
	}
}

// readClock makes the handler of an operation on the current time.
func readClock(f func(now int64, a words) int64) handler {
	return compute(func(v *Executor, a words) int64 {
		if v.tracking != nil {
			v.tracking.Read |= clockBit
		}
		return f(timeAt(v.now), a)
	})
}

// setClock makes the handler of an operation that changes when a timer fires.
func setClock(f func(*Executor, words) int64) handler {
	return compute(func(v *Executor, a words) int64 {
		if v.tracking != nil {
			v.tracking.Write |= clockBit
		}
		if v.check {
			panic("timer in " + v.readOnly())
		}
		return f(v, a)
	})
}

// fatal makes the handler of an assertion that fails, named like the method.
// Error and Errorf stop the actor like Fatal. The path ends at the first
// failure either way, so later output would not show.
func fatal(name string) handler {
	return func(v *Executor, c *ssa.CallCommon, _ words) (int64, outcome) {
		v.failure = fmt.Sprintf("%s: %s", v.t.site(), v.assertionMessage(name, c.Args))
		v.violation = true
		return 0, stopped
	}
}

// rejected fails the path at a function that ModelConfig.Reject names.
var rejected = &intrinsic{name: "reject", run: func(v *Executor, c *ssa.CallCommon, _ words) (int64, outcome) {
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
	if fn != nil {
		base := fn
		if orig := fn.Origin(); orig != nil {
			base = orig
		}
		if base.Pkg != nil && base.Pkg.Pkg.Path() == "github.com/loov/schedtest" {
			if recv := base.Signature.Recv(); recv != nil {
				if ptr, ok := recv.Type().(*types.Pointer); ok && special(ptr.Elem()) == "github.com/loov/schedtest.History" {
					return "schedtest.History." + base.Name()
				}
			} else {
				switch base.Name() {
				case "Lanes", "Scratch", "InferLanes", "Transition":
					return "schedtest." + base.Name()
				}
			}
		}
		if base.Pkg != nil && base.Pkg.Pkg.Path() == "slices" && base.Name() == "Grow" {
			return "slices.Grow"
		}
		if base.Pkg != nil && base.Pkg.Pkg.Path() == "slices" && base.Name() == "Contains" {
			if t, ok := fn.Signature.Params().At(1).Type().Underlying().(*types.Basic); ok && t.Info()&(types.IsBoolean|types.IsInteger|types.IsString) != 0 {
				return "slices.Contains"
			}
		}
		if base.Pkg != nil && base.Pkg.Pkg.Path() == "sync/atomic" {
			return atomicName(base)
		}
		if base.Pkg != nil && base.Pkg.Pkg.Path() == "sync" {
			if name := counterName(fn); name != "" {
				return name
			}
		}
	}
	// The lock state stubs are generic, and their instances have no
	// package.
	if fn != nil && fn.Signature.Recv() == nil {
		base := fn
		if orig := fn.Origin(); orig != nil {
			base = orig
		}
		if op := contract.Operations[base.Name()]; op != "" {
			return "contract." + op
		}
	}
	if fn == nil || fn.Pkg == nil {
		return ""
	}
	pkg := fn.Pkg.Pkg.Path()
	if pkg == libModelPath {
		switch fn.Name() {
		case "yield", "condJoin", "condPark", "errorChildren", "assignError", "sameError", "errorf", "hash":
			return "libmodel." + fn.Name()
		}
	}
	if pkg == "runtime/trace" {
		switch fn.Name() {
		case "IsEnabled", "NewTask":
			return "trace." + fn.Name()
		case "End":
			if fn.Signature.Recv() != nil && strings.HasSuffix(fn.Signature.Recv().Type().String(), ".Task") {
				return "trace.End"
			}
		}
	}
	if pkg == "syscall" && fn.Name() == "Error" && fn.Signature.Recv() != nil && special(fn.Signature.Recv().Type()) == "syscall.Errno" {
		return "syscall.Errno.Error"
	}
	if pkg == "strings" && fn.Signature.Recv() == nil && stringFunctions["strings."+fn.Name()] != nil {
		return pkg + "." + fn.Name()
	}
	if pkg == "errors" && (fn.Name() == "As" || fn.Name() == "New" || fn.Name() == "Join" || fn.Name() == "Is" || fn.Name() == "Unwrap") || pkg == "fmt" && (fn.Name() == "Errorf" || fn.Name() == "Sprintf" || fn.Name() == "Sprint" || fn.Name() == "Sprintln") {
		return pkg + "." + fn.Name()
	}
	if pkg == "strconv" && (fn.Name() == "Itoa" || fn.Name() == "FormatBool") {
		return pkg + "." + fn.Name()
	}
	if pkg == "math/bits" && bitFunctions["bits."+fn.Name()] != nil {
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
