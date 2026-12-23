package schedtest

import (
	"go/types"
	"math"
)

// Contexts live in the copied heap. Parents precede children in
// allocation order, so cancellation can propagate in one forward pass.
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
	ctxTimer
	ctxObserved
	ctxWords
)

const (
	canceled         int64 = -1
	deadlineExceeded int64 = -2
)

// A context keeps its deadline as a time.Time word, and zero stands for no
// deadline. zeroDeadline stands for the zero Time.
const zeroDeadline int64 = math.MinInt64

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
	case v.Load(x+ctxTimer) != 0:
		return timerKind
	default:
		return cancelKind
	}
}

// contextDeadline encodes the deadline passed to WithDeadline.
func contextDeadline(t int64) int64 {
	if t == 0 {
		return zeroDeadline
	}
	return t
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
func (v *Executor) newContext(parent, due, timeoutCause int64) int64 {
	if parent == 0 {
		panic(libraryPanic("cannot create context from nil parent"))
	}
	a := v.backingStore(ctxWords, contextStorage, nil)
	v.Store(a+ctxParent, parent)
	v.Store(a+ctxDone, v.channel(0, nil))
	v.Store(a+ctxTimeoutCause, timeoutCause)
	timer := due != 0
	parent = v.cancelSource(parent)
	if parent > 0 {
		v.contextDone(parent) // propagation observes the parent channel
		if d := v.Load(parent + ctxDeadline); d != 0 && (due == 0 || d < due) {
			due = d
			timer = false
		}
	}
	v.Store(a+ctxTimer, boolWord(timer))
	v.Store(a+ctxDeadline, due)
	tail := v.contextRoot
	for v.Load(tail) != 0 {
		tail = v.Load(tail) + ctxNext
	}
	v.Store(tail, a)
	v.cancelContexts(0, 0)
	return v.pack(a, a)
}

// cancel cancels the context and propagates the cause to its descendants.
func (v *Executor) cancel(addr, cause int64) {
	if addr == 0 {
		panic(nilDereference)
	}
	v.act()
	v.cancelContexts(addr, cause)
}

// cancelContexts marks affected contexts done and makes their cancellation
// callbacks eligible to run. Its writes go through Executor.Store so order
// reductions and the replay history see them.
//
// Contexts are visited in creation order. When a parent and child share a
// deadline, the parent is canceled first and the child takes the parent's
// cause. Go can also fire the child's timer first and report the child's
// own timeout cause. The model does not explore that order.
func (s *image) cancelContexts(cancel, cause int64) {
	if s.contextRoot == 0 {
		return
	}
	v := Executor{image: s}
	link := s.contextRoot
	for a := s.load(link); a != 0; a = s.load(link) {
		var err, reason int64
		if p := s.cancelSource(s.load(a + ctxParent)); p > 0 {
			err, reason = s.load(p+ctxErr), s.load(p+ctxCause)
		}
		if a == cancel {
			err, reason = canceled, cause
		}
		if due := s.load(a + ctxDeadline); err == 0 && due != 0 && due <= timeAt(s.now) {
			err, reason = deadlineExceeded, s.load(a+ctxTimeoutCause)
		}
		if err != 0 {
			if reason == 0 {
				reason = err
			}
			s.startCallbacks(a)
			v.Store(a+ctxCause, reason)
			v.Store(a+ctxErr, err)
			if s.load(a+ctxObserved) == 0 {
				v.Store(a+ctxDone, s.closedDone)
			} else {
				v.Store(s.load(a+ctxDone)+1, 1)
			}
			// A canceled context no longer needs clock or parent
			// notifications. Its callers can still hold it or Done.
			v.Store(link, s.load(a+ctxNext))
			v.Store(a+ctxNext, 0)
			v.Store(a+ctxTimeoutCause, 0)
		} else {
			link = a + ctxNext
		}
	}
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
		if a > 0 {
			switch d := v.Load(a + ctxDeadline); d {
			case 0:
			case zeroDeadline:
				return v.pack(0, 1)
			default:
				return v.pack(d, 1)
			}
		}
		return v.pack(0, 0)
	default:
		panic(limitation("unsupported context method " + name))
	}
	return 0
}
