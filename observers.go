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

// hookUse says what relies on a field of Machine.
type hookUse uint8

const (
	inWalk     hookUse = 1 << iota // the lane walk, which would ignore a change
	inEntry                        // the proof behind ReductionEntry
	inRecord                       // the recorded accesses of ReductionPartialOrder
	inPlan                         // Plan.Replay calls it, or gets the same from Setup
	notInPlan                      // Plan.Replay refuses a plan that sets it
	searchOnly                     // only the search or the report of a failure uses it
)

// machineHooks has a row for each exported field of Machine. A shortcut
// that replaces the machine or a callback is off if the caller changed a
// field that it relies on.
var machineHooks = [...]struct {
	name string
	use  hookUse
}{
	{"Initial", inWalk | inEntry | inPlan},
	{"Actors", inWalk | inEntry | inPlan},
	{"Offer", inWalk | inEntry | inRecord | inPlan},
	{"Resume", inWalk | inEntry | inRecord | inPlan},
	// A replacement Check can observe actor positions directly.
	{"Check", inWalk | inEntry | inPlan},
	// Explore refuses a reduction with CheckTransition, Eventually or
	// Responses, so ReductionEntry does not rely on them.
	{"CheckTransition", inWalk | inPlan},
	// ReductionEntry keeps every terminal state, so Terminal sees the same
	// states. Verify relies on that.
	{"Terminal", inWalk | inPlan},
	{"Eventually", inWalk | inPlan},
	{"Responses", inWalk | notInPlan},
	{"Delay", inWalk | inEntry | inPlan},
	{"ClockAccess", inWalk | searchOnly},
	// The replay of a failure uses the machine of the caller, so the walk
	// does not need Site, Changes and History.
	{"Site", searchOnly},
	{"StorageBytes", inWalk | searchOnly},
	{"Changes", searchOnly},
	{"History", searchOnly},
	// Canonical only applies with symmetry, which ReductionEntry refuses.
	{"Canonical", inWalk | searchOnly},
	{"Unstarted", inWalk | searchOnly},
	{"Representative", inWalk | searchOnly},
	{"Access", inWalk | inRecord | searchOnly},
	{"Mutation", inWalk | searchOnly},
	{"CompiledBlocks", inWalk | searchOnly},
}

// unchanged reports whether two machines agree in the fields with the given
// use.
func (m *Machine[Snapshot]) unchanged(original *Machine[Snapshot], use hookUse) bool {
	return m.changed(original, use) == ""
}

// changed returns the name of the first field with the given use in which two
// machines differ, or an empty string.
func (m *Machine[Snapshot]) changed(original *Machine[Snapshot], use hookUse) string {
	a, b := reflect.ValueOf(m).Elem(), reflect.ValueOf(original).Elem()
	for _, row := range machineHooks {
		if row.use&use != 0 && !sameField(a.FieldByName(row.name), b.FieldByName(row.name)) {
			return row.name
		}
	}
	return ""
}

// sameField compares functions as closures, see observer, slices by their
// backing array and length, and maps by identity.
func sameField(f, g reflect.Value) bool {
	switch f.Kind() {
	case reflect.Func:
		return reflect.ValueOf(f.Interface()) == reflect.ValueOf(g.Interface())
	case reflect.Slice:
		return f.Len() == g.Len() && f.UnsafePointer() == g.UnsafePointer()
	case reflect.Map:
		return f.UnsafePointer() == g.UnsafePointer()
	}
	// A value that cannot be compared, such as a struct holding a slice,
	// counts as changed.
	return f.Comparable() && g.Comparable() && f.Equal(g)
}

// bindSymmetricWalk supplies a fresh machine for symmetry searches.
// Its states only need to survive until DFS returns to their parent.
// Canonical keys must remain valid for the entire walk. Replays, graph
// recording and verification always use the original machine.
func (m *Machine[Snapshot]) bindSymmetricWalk(newWalk func() Machine[Snapshot]) {
	original := *m
	m.walkFactory = func(current Machine[Snapshot]) Machine[Snapshot] {
		if !current.unchanged(&original, inWalk) {
			return current
		}
		return newWalk()
	}
}
