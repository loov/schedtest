package model

import "go/types"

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
	ctxWords
)

const (
	canceled         word = -1
	deadlineExceeded word = -2
)

// Value contexts inherit cancellation. WithoutCancel keeps the value
// chain but has no key, deadline or cancellation source.
func (v *vm) wrapContext(parent, key, value word) word {
	if parent == 0 {
		panic("nil parent context")
	}
	a := v.backingStore(ctxWords, contextStorage, nil)
	v.put(a+ctxParent, parent)
	v.put(a+ctxKey, key)
	v.put(a+ctxValue, value)
	return a
}

func (s *image) cancelSource(a word) word {
	for a > 0 && s.load(a+ctxKey) != 0 {
		a = s.load(a + ctxParent)
	}
	return a
}

func (v *vm) contextValue(a, key word) word {
	if a == 0 {
		panic("nil context")
	}
	if key == 0 {
		return 0
	}
	for ; a > 0; a = v.get(a + ctxParent) {
		if v.get(a+ctxKey) == key {
			return v.get(a + ctxValue)
		}
	}
	return 0
}

func (v *vm) withValue(a, key, value word) word {
	if key == 0 || !types.Comparable(v.tables[v.dynamicType(key)-1].typ) {
		panic("invalid context key")
	}
	return v.wrapContext(a, key, value)
}

func (v *vm) newContext(parent, due, timeoutCause word) word {
	if parent == 0 {
		panic("nil parent context")
	}
	a := v.backingStore(ctxWords, contextStorage, nil)
	v.put(a+ctxParent, parent)
	v.put(a+ctxDone, v.channel(0, nil))
	v.put(a+ctxTimeoutCause, timeoutCause)
	parent = v.cancelSource(parent)
	if parent > 0 {
		if d := v.get(parent + ctxDeadline); d != 0 && (due == 0 || d < due) {
			due = d
		}
	}
	v.put(a+ctxDeadline, due)
	tail := v.contextRoot
	for v.get(tail) != 0 {
		tail = v.get(tail) + ctxNext
	}
	v.put(tail, a)
	v.cancelContexts(0, 0)
	return v.pack(a, a)
}

func (v *vm) cancel(addr, cause word) {
	if v.check {
		panic("cancel in invariant")
	}
	if addr == 0 {
		panic("nil cancel function")
	}
	v.cancelContexts(addr, cause)
}

func (s *image) cancelContexts(cancel, cause word) {
	if s.contextRoot == 0 {
		return
	}
	link := s.contextRoot
	for a := s.load(link); a != 0; a = s.load(link) {
		var err, reason word
		if p := s.cancelSource(s.load(a + ctxParent)); p > 0 {
			err, reason = s.load(p+ctxErr), s.load(p+ctxCause)
		}
		if a == cancel {
			err, reason = canceled, cause
		}
		if due := s.load(a + ctxDeadline); err == 0 && due != 0 && due <= s.now {
			err, reason = deadlineExceeded, s.load(a+ctxTimeoutCause)
		}
		if err != 0 {
			if reason == 0 {
				reason = err
			}
			s.startCallbacks(a)
			s.store(a+ctxCause, reason)
			s.store(a+ctxErr, err)
			s.store(s.load(a+ctxDone)+1, 1)
			// A canceled context no longer needs clock or parent
			// notifications. Its callers can still hold it or Done.
			s.store(link, s.load(a+ctxNext))
			s.store(a+ctxNext, 0)
			s.store(a+ctxTimeoutCause, 0)
		} else {
			link = a + ctxNext
		}
	}
}

func (v *vm) contextMethod(a word, name string) word {
	if a == 0 {
		panic("nil context")
	}
	a = v.cancelSource(a)
	switch name {
	case "Cause":
		if a > 0 {
			return v.get(a + ctxCause)
		}
	case "Done":
		if a > 0 {
			return v.get(a + ctxDone)
		}
	case "Err":
		if a > 0 {
			return v.get(a + ctxErr)
		}
	case "Deadline":
		var d word
		if a > 0 {
			d = v.get(a + ctxDeadline)
		}
		return v.pack(d, flag(d != 0))
	default:
		panic("unsupported context method " + name)
	}
	return 0
}
