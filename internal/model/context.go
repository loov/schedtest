package model

// Contexts live in the copied heap. Parents precede children in
// allocation order, so cancellation can propagate in one forward pass.
const (
	ctxParent = iota
	ctxDone
	ctxErr
	ctxDeadline
	ctxNext
	ctxWords
)

const (
	canceled         word = -1
	deadlineExceeded word = -2
)

func (v *vm) newContext(parent, due word) word {
	if parent == 0 {
		panic("nil parent context")
	}
	a := v.backingStore(ctxWords, contextStorage, nil)
	v.put(a+ctxParent, parent)
	v.put(a+ctxDone, v.channel(0, nil))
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
	v.cancelContexts(0)
	return v.pack(a, a)
}

func (v *vm) cancel(addr word) {
	if v.check {
		panic("cancel in invariant")
	}
	if addr == 0 {
		panic("nil cancel function")
	}
	v.cancelContexts(addr)
}

func (s *image) cancelContexts(cancel word) {
	if s.contextRoot == 0 {
		return
	}
	link := s.contextRoot
	for a := s.load(link); a != 0; a = s.load(link) {
		var err word
		if p := s.load(a + ctxParent); p > 0 {
			err = s.load(p + ctxErr)
		}
		if a == cancel {
			err = canceled
		}
		if due := s.load(a + ctxDeadline); err == 0 && due != 0 && due <= s.now {
			err = deadlineExceeded
		}
		if err != 0 {
			s.store(a+ctxErr, err)
			s.store(s.load(a+ctxDone)+1, 1)
			// A canceled context no longer needs clock or parent
			// notifications. Its callers can still hold it or Done.
			s.store(link, s.load(a+ctxNext))
			s.store(a+ctxNext, 0)
			s.store(a+ctxParent, 0)
		} else {
			link = a + ctxNext
		}
	}
}

func (v *vm) contextMethod(a word, name string) word {
	if a == 0 {
		panic("nil context")
	}
	switch name {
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
