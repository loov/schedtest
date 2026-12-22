package schedtest

import (
	"reflect"
	"time"
)

// Observers inspect the current state without copying it during a compact
// search. They must neither modify the state nor retain its address.
type Observers[Snapshot comparable] struct {
	Check          func(*Snapshot) error
	Terminal       func(*Snapshot) error
	Delay          func(*Snapshot) time.Duration
	Representative func(*Snapshot, int) bool
}

// BindObservers associates pointer equivalents with the current value
// callbacks. Generated plans use these during compact searches. Each
// observer must give the same result as its corresponding callback.
// Replacing or clearing a callback disables its observer.
func (m *Machine[Snapshot]) BindObservers(o Observers[Snapshot]) {
	m.bound = &boundObservers[Snapshot]{o, m.Check, m.Terminal, m.Delay, m.Representative}
}

// boundObservers remembers the value callbacks that correspond to a set of
// pointer observers.
type boundObservers[S comparable] struct {
	views           Observers[S]
	check, terminal func(S) error
	delay           func(S) time.Duration
	representative  func(S, int) bool
}

// observers selects the compact callbacks once per search. Closures with the
// same code address can capture different values.
func (m *Machine[Snapshot]) observers() Observers[Snapshot] {
	b := m.bound
	if b == nil {
		b = &boundObservers[Snapshot]{}
	}
	o := b.views
	o.Check = observer(m.Check, b.check, o.Check)
	o.Terminal = observer(m.Terminal, b.terminal, o.Terminal)
	o.Delay = observer(m.Delay, b.delay, o.Delay)
	// Compare closures as in observer.
	if o.Representative == nil || m.Representative == nil || reflect.ValueOf(m.Representative) != reflect.ValueOf(b.representative) {
		o.Representative = nil
		if f := m.Representative; f != nil {
			o.Representative = func(s *Snapshot, id int) bool { return f(*s, id) }
		}
	}
	return o
}

// observer uses the pointer callback while the original value callback is
// installed and otherwise calls the replacement. Comparing reflect.Value
// structs compares the closure pointers they hold, unlike Value.Pointer,
// which returns only the code address shared by every closure of one
// function literal.
func observer[S, R any](f, original func(S) R, view func(*S) R) func(*S) R {
	if f == nil {
		return nil
	}
	if view != nil && reflect.ValueOf(f) == reflect.ValueOf(original) {
		return view
	}
	return func(s *S) R { return f(*s) }
}

// bindSymmetricWalk supplies a fresh machine for symmetry searches.
// Its states only need to survive until DFS returns to their parent.
// Canonical keys must remain valid for the entire walk. Replays, graph
// recording and verification always use the original machine. A caller
// that changes an exported field after binding gets its own machine back,
// since the fresh walk would ignore the change. The fields that only
// describe a failure do not matter, because its replay uses the original.
func (m *Machine[Snapshot]) bindSymmetricWalk(newWalk func() Machine[Snapshot]) {
	original := *m
	m.walkFactory = func(current Machine[Snapshot]) Machine[Snapshot] {
		o := original
		o.Site, o.Changes, o.History = current.Site, current.Changes, current.History
		if !sameExported(current, o) {
			return current
		}
		return newWalk()
	}
}

// sameExported reports whether two structs hold the same exported fields.
// Functions compare as closures, see observer, slices by their backing
// array and length, and maps by identity.
func sameExported(a, b any) bool {
	x, y := reflect.ValueOf(a), reflect.ValueOf(b)
	for i := range x.NumField() {
		if !x.Type().Field(i).IsExported() {
			continue
		}
		f, g := x.Field(i), y.Field(i)
		switch f.Kind() {
		case reflect.Func:
			if reflect.ValueOf(f.Interface()) != reflect.ValueOf(g.Interface()) {
				return false
			}
		case reflect.Slice:
			if f.Len() != g.Len() || f.UnsafePointer() != g.UnsafePointer() {
				return false
			}
		case reflect.Map:
			if f.UnsafePointer() != g.UnsafePointer() {
				return false
			}
		default:
			// A value that cannot be compared, such as a struct holding
			// a slice, counts as changed.
			if !f.Comparable() || !g.Comparable() || !f.Equal(g) {
				return false
			}
		}
	}
	return true
}
