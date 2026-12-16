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
	if o.Representative == nil || m.Representative == nil || reflect.ValueOf(m.Representative) != reflect.ValueOf(b.representative) {
		o.Representative = nil
		if f := m.Representative; f != nil {
			o.Representative = func(s *Snapshot, id int) bool { return f(*s, id) }
		}
	}
	return o
}

// observer uses the pointer callback while the original value callback is
// installed and otherwise calls the replacement.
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
// recording and verification always use the original machine.
func (m *Machine[Snapshot]) bindSymmetricWalk(newWalk func() Machine[Snapshot]) {
	original := *m
	m.walkFactory = func(current Machine[Snapshot]) Machine[Snapshot] {
		if current.Initial != original.Initial || current.Actors != original.Actors ||
			reflect.ValueOf(current.Offer) != reflect.ValueOf(original.Offer) ||
			reflect.ValueOf(current.Resume) != reflect.ValueOf(original.Resume) ||
			reflect.ValueOf(current.Check) != reflect.ValueOf(original.Check) ||
			reflect.ValueOf(current.Terminal) != reflect.ValueOf(original.Terminal) ||
			reflect.ValueOf(current.Delay) != reflect.ValueOf(original.Delay) ||
			reflect.ValueOf(current.StorageBytes) != reflect.ValueOf(original.StorageBytes) ||
			reflect.ValueOf(current.Canonical) != reflect.ValueOf(original.Canonical) ||
			reflect.ValueOf(current.Representative) != reflect.ValueOf(original.Representative) {
			return current
		}
		return newWalk()
	}
}
