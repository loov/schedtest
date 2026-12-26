package schedtest

import (
	"go/types"
)

// Contexts live in the copied heap. Parents precede children in
// allocation order, so a forward pass can finish propagation.
const (
	ctxParent = iota
	ctxDone
	ctxErr
	ctxDeadline
	ctxNext
	ctxKey
	ctxValue
	ctxCause
	ctxTimeoutCause
	ctxDeadlineKind
	ctxObserved
	ctxWords
)

const (
	canceled         int64 = -1
	deadlineExceeded int64 = -2
)

// Every time.Time word denotes a valid deadline, including zero.
const (
	noDeadline int64 = iota
	ownDeadline
	expiredDeadline // timerCtx created with a deadline already past
	inheritedDeadline
)

// Contexts have the same public methods but distinct dynamic types.
const (
	backgroundKind = iota
	todoKind
	valueKind
	detachedKind
	timerKind
	cancelKind
)

var contextNames = [...]string{
	backgroundKind: "context.backgroundCtx",
	todoKind:       "context.todoCtx",
	valueKind:      "*context.valueCtx",
	detachedKind:   "context.withoutCancelCtx",
	timerKind:      "*context.timerCtx",
	cancelKind:     "*context.cancelCtx",
}

func (a *analysis) initContextTypes(ctx types.Type) {
	if a.contextTypes[0] != nil {
		return
	}
	stringer := methodSet("String", types.Typ[types.String])
	methods := types.NewInterfaceType(nil, []types.Type{ctx, stringer}).Complete()
	for i, name := range contextNames {
		a.contextTypes[i] = types.NewNamed(types.NewTypeName(0, nil, name, nil), methods, nil)
	}
}

func (v *Executor) contextKind(x int64) int {
	switch {
	case x == backgroundContext:
		return backgroundKind
	case x == todoContext:
		return todoKind
	case v.Load(x+ctxKey) != 0:
		return valueKind
	case v.Load(x+ctxDone) == 0:
		return detachedKind
	}
	switch v.Load(x + ctxDeadlineKind) {
	case ownDeadline, expiredDeadline:
		return timerKind
	default:
		return cancelKind
	}
}

// wrapContext keeps the parent's values. A value wrapper inherits
// cancellation, while WithoutCancel drops the deadline and cancellation
// source.
func (v *Executor) wrapContext(parent, key, value int64) int64 {
	if parent == 0 {
		panic(libraryPanic("cannot create context from nil parent"))
	}
	// WithoutCancel returns a comparable value containing just its parent.
	if key == 0 {
		for _, objects := range [][]object{v.fixed, v.objects} {
			for _, obj := range objects {
				if b, ok := obj.elem.(*backing); ok && b.kind == contextStorage && v.contextKind(obj.base) == detachedKind && v.Load(obj.base+ctxParent) == parent {
					return obj.base
				}
			}
		}
	}
	a := v.backingStore(ctxWords, contextStorage, nil)
	v.Store(a+ctxParent, parent)
	v.Store(a+ctxKey, key)
	v.Store(a+ctxValue, value)
	return a
}

// cancelSource follows value wrappers to the context that supplies
// cancellation.
func (s *image) cancelSource(a int64) int64 {
	for a > 0 && s.load(a+ctxKey) != 0 {
		a = s.load(a + ctxParent)
	}
	if a > 0 && s.load(a+ctxDone) == 0 {
		// WithoutCancel keeps the value chain but ends the cancellation chain.
		return backgroundContext
	}
	return a
}

// contextValue returns the nearest binding for key in the parent chain.
func (v *Executor) contextValue(a, key int64) int64 {
	if a == 0 {
		panic(nilDereference)
	}
	if key == 0 {
		return 0
	}
	for ; a > 0; a = v.Load(a + ctxParent) {
		if v.equalWords(v.Load(a+ctxKey), key) {
			return v.Load(a + ctxValue)
		}
	}
	return 0
}

// withValue adds a key and value without changing the parent's cancellation
// behavior.
func (v *Executor) withValue(a, key, value int64) int64 {
	switch {
	case a == 0:
		// wrapContext rejects the parent before Go looks at the key.
	case key == 0:
		panic(libraryPanic("nil key"))
	case !types.Comparable(v.dynamicType(key)):
		panic(libraryPanic("key is not comparable"))
	}
	return v.wrapContext(a, key, value)
}

// newContext creates a cancellable child with a logical deadline and timeout
// cause.
func (v *Executor) newContext(parent, kind, due, timeoutCause int64) int64 {
	if parent == 0 {
		panic(libraryPanic("cannot create context from nil parent"))
	}
	// Contracts cannot register a cancellation source, including one
	// whose deadline has already passed and would skip the list.
	if v.mode == inContract {
		panic(misuse(v.readOnly() + " changed shared state"))
	}
	a := v.backingStore(ctxWords, contextStorage, nil)
	v.Store(a+ctxParent, parent)
	v.Store(a+ctxDone, v.channel(0, nil))
	v.Store(a+ctxTimeoutCause, timeoutCause)
	parent = v.cancelSource(parent)
	if parent > 0 {
		v.finishCancellation(parent)
		v.contextDone(parent) // propagation observes the parent channel
		if d := v.Load(parent + ctxDeadline); v.Load(parent+ctxDeadlineKind) != noDeadline && (kind == noDeadline || v.subTime(d, due) < 0) {
			due = d
			kind = inheritedDeadline
		}
	}
	if kind == ownDeadline && min(due, lastTime) <= timeAt(v.now) {
		kind = expiredDeadline
	}
	v.Store(a+ctxDeadlineKind, kind)
	v.Store(a+ctxDeadline, due)
	// A new child of a canceled parent is already done on return.
	if parent > 0 && v.Load(parent+ctxErr) != 0 {
		v.closeContext(a, v.Load(parent+ctxErr), v.Load(parent+ctxCause))
	} else if kind == expiredDeadline {
		v.closeContext(a, deadlineExceeded, timeoutCause)
	} else {
		link := v.contextRoot
		if tail := v.Load(v.contextTail); tail != 0 {
			link = tail + ctxNext
		}
		v.Store(link, a)
		v.Store(v.contextTail, a)
	}
	return v.pack(a, a)
}

// A canceled context stays on the list until its walk finishes. An
// explicit cancel has a calling actor to resume it. Each expired deadline
// needs a separate scheduler choice, in list order even after collection.
func (s *image) deadlineRoots(yield func(int64) bool) {
	for a := s.load(s.contextRoot); a != 0; a = s.load(a + ctxNext) {
		if s.load(a+ctxErr) == deadlineExceeded && !yield(a) {
			return
		}
	}
}

// hasChildren reports whether closing Done leaves a walk to finish.
func (s *image) hasChildren(parent int64) bool {
	for _, tm := range s.timers {
		if tm.ctx == parent && tm.callback != 0 {
			return true
		}
	}
	for a := s.load(parent + ctxNext); a != 0; a = s.load(a + ctxNext) {
		if s.cancelSource(s.load(a+ctxParent)) == parent {
			return true
		}
	}
	return false
}

// A probe that needs another actor to finish a cancellation cannot
// proceed. Leave its frames suspended as for a blocked mutex.
type blockedProbe struct{}

// finishCancellation models acquiring the parent's mutex. The canceler
// holds it until it has canceled the children. Cause and registrations
// on a canceled parent must wait for that walk to finish.
func (v *Executor) finishCancellation(parent int64) {
	if v.Load(parent+ctxErr) == 0 {
		return
	}
	if v.mode == inActor {
		v.propagate(parent, false)
		return
	}
	// A canceled context remains linked until the walk finishes.
	if v.Load(parent+ctxNext) != 0 || v.Load(v.contextTail) == parent {
		if v.runsIn(inProbe) {
			panic(blockedProbe{})
		}
		panic(limitation("waiting for context cancellation in " + v.readOnly()))
	}
}

// cancel closes the parent's Done first. Retry the call after a gap to
// finish the walk before returning, including in deferred calls.
func (v *Executor) cancel(_ behavior, a words) bool {
	addr, cause := notNil(a[0]), a[1]
	v.act()
	if v.Load(addr+ctxErr) == 0 {
		v.closeContext(addr, canceled, cause)
		if v.mode == inActor || v.mode == inProbe {
			v.t.removing = true
		}
		if v.hasChildren(addr) && v.gap("context.cancel") {
			return true
		}
	} else if v.mode == inProbe {
		v.finishCancellation(addr)
	}
	if v.propagate(addr, v.mode == inActor) && v.gap("context.cancel") {
		return true
	}
	// cancelCtx removes itself only on the winning call. A live timer
	// returns a cancel function that always removes it. An expired
	// deadline removes itself at creation and returns cancel(false).
	if (v.mode == inActor || v.mode == inProbe) && (v.t.removing || v.Load(addr+ctxDeadlineKind) == ownDeadline) {
		v.t.removing = false
		if parent := v.cancelSource(v.Load(addr + ctxParent)); parent > 0 {
			v.finishCancellation(parent)
		}
	}
	return false
}

// propagate visits one cancellation tree in creation order. An already
// canceled child keeps its own cause. Its children still have to be
// canceled before the parent can return.
// If allowed, yield after dispatching callbacks so they can observe
// still-live children. Report whether the walk needs another step.
func (v *Executor) propagate(root int64, allowGap bool) bool {
	if allowGap && v.startCallbacks(root) && v.hasChildren(root) {
		return true
	}
	walk := make(map[int64]bool)
	v.visitContexts(func(a int64) bool {
		if a == root {
			v.act()
		} else {
			parent := v.cancelSource(v.load(a + ctxParent))
			if !walk[parent] {
				return false
			}
			if v.Load(a+ctxErr) == 0 {
				v.closeContext(a, v.Load(parent+ctxErr), v.Load(parent+ctxCause))
			} else if v.mode == inProbe {
				v.finishCancellation(a)
			}
		}
		if a != root || !allowGap {
			v.startCallbacks(a)
		}
		walk[a] = true
		return true
	})
	return false
}

// expireContexts closes Done for each due timer. Inherited deadlines
// have no timer of their own. When deadlines coincide the parent wins,
// even if an intermediate child is still waiting for propagation.
func (v *Executor) expireContexts() {
	v.visitContexts(func(a int64) bool {
		if v.load(a+ctxDeadlineKind) != ownDeadline || v.load(a+ctxErr) != 0 ||
			min(v.load(a+ctxDeadline), lastTime) > timeAt(v.now) {
			return false
		}
		for p := v.cancelSource(v.load(a + ctxParent)); p > 0; p = v.cancelSource(v.load(p + ctxParent)) {
			// An explicit cancel can still be walking the tree when
			// this timer fires. Only another deadline takes priority.
			if v.Load(p+ctxErr) == deadlineExceeded {
				return false
			}
		}
		v.closeContext(a, deadlineExceeded, v.load(a+ctxTimeoutCause))
		return !v.hasChildren(a)
	})
}

// visitContexts unlinks completed walks. Its writes go through Store so
// order reductions and the replay history see them.
func (v *Executor) visitContexts(finished func(int64) bool) {
	s := v.image
	if s.contextRoot == 0 {
		return
	}
	link := s.contextRoot
	var tail int64
	for a := s.load(link); a != 0; a = s.load(link) {
		if finished(a) {
			v.Store(link, s.load(a+ctxNext))
			v.Store(a+ctxNext, 0)
		} else {
			tail = a
			link = a + ctxNext
		}
	}
	if s.load(s.contextTail) != tail {
		v.Store(s.contextTail, tail)
	}
}

// closeContext publishes cancellation before walking the children.
func (v *Executor) closeContext(a, err, reason int64) {
	if reason == 0 {
		reason = err
	}
	v.Store(a+ctxCause, reason)
	v.Store(a+ctxErr, err)
	if v.load(a+ctxObserved) == 0 {
		v.Store(a+ctxDone, v.closedDone)
	} else {
		v.Store(v.load(a+ctxDone)+1, 1)
	}
	v.Store(a+ctxTimeoutCause, 0)
}

// contextErr reads an error that cancellation sets once. Only a nil result
// can change after the read, so any other does not count as an act.
func (v *Executor) contextErr(addr int64) int64 {
	err := v.Load(addr)
	if err == 0 {
		v.act()
	}
	return err
}

// contextDone records when a program first observes a live Done channel.
// A read-only check can inspect the channel without changing the state.
func (v *Executor) contextDone(a int64) int64 {
	done := v.Load(a + ctxDone)
	if done != 0 && done != v.closedDone && v.mode != inInvariant && v.mode != inContract && v.Load(a+ctxObserved) == 0 {
		v.act()
		v.Store(a+ctxObserved, 1)
	}
	return done
}

// contextMethod reads a modeled context property by method name.
func (v *Executor) contextMethod(a int64, name string) int64 {
	if a == 0 {
		panic(nilDereference)
	}
	a = v.cancelSource(a)
	switch name {
	case "Cause":
		if a > 0 {
			v.finishCancellation(a)
			return v.contextErr(a + ctxCause)
		}
	case "Done":
		if a > 0 {
			return v.contextDone(a)
		}
	case "Err":
		if a > 0 {
			return v.contextErr(a + ctxErr)
		}
	case "Deadline":
		if a > 0 && v.Load(a+ctxDeadlineKind) != noDeadline {
			return v.pack(v.Load(a+ctxDeadline), 1)
		}
		return v.pack(0, 0)
	default:
		panic(limitation("unsupported context method " + name))
	}
	return 0
}
