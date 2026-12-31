package native

import "github.com/loov/schedtest/internal/search"

// Encoder appends the values that identify a state. Write them in the same
// order on every call.
type Encoder interface {
	// EncodeState appends the values that determine the next choices and their
	// outcomes.
	EncodeState(*State)
}

// Int appends an integer to the state.
func (s *State) Int(x int) { s.key.Number(uint64(x)) }

// Bool appends a boolean to the state.
func (s *State) Bool(x bool) {
	var b byte
	if x {
		b = 1
	}
	s.key.Bytes = append(s.key.Bytes, b)
}

// String appends a length-prefixed string to the state.
func (s *State) String(x string) { s.key.String(x) }

// Track adds private locals to the state key. Call it once before the first
// step. Only the actor may change these values, and only between steps.
// Include any data that can change while the actor waits in Scheduler.State.
// The entry step of a scenario actor or timer callback does not count.
func (a *Actor) Track(f Encoder) {
	if f == nil || a.frame != nil {
		panic(search.Misuse("schedtest: expected one actor frame"))
	}
	if a.stepped {
		panic(search.Misuse("schedtest: call Track before the first step"))
	}
	a.frame = &trackedFrame{encoder: f}
}

// trackedFrame pairs an actor's local encoder with a reusable buffer for its
// digest.
type trackedFrame struct {
	pending bool // snapshot after collecting actor failures
	encoder Encoder
	scratch State
}

// snapshot encodes the actor's locals when it parks. The digest stays valid
// until the actor runs again.
func (f *trackedFrame) snapshot(s *State) uint64 {
	f.scratch.encoding = s.encoding
	f.scratch.key.Reset()
	f.encoder.EncodeState(&f.scratch)
	return f.scratch.digest()
}

// Uint64 appends all 64 bits, including on 32-bit hosts.
func (s *State) Uint64(x uint64) { s.key.Number(x) }

// Fragment caches a digest of part of the state. Create it in setup
// and call Invalidate on every write to that part.
type Fragment struct {
	scratch State
	digest  uint64
	valid   bool
}

// Invalidate marks the contents as changed.
func (f *Fragment) Invalidate() { f.valid = false }

// Append adds the cached digest to s. It calls encode on first use and
// after Invalidate. Audit calls encode every time to detect missed writes.
func (f *Fragment) Append(s *State, encode func(*State)) {
	if !f.valid || s.audit {
		f.scratch.encoding = s.encoding
		f.scratch.key.Reset()
		encode(&f.scratch)
		next := f.scratch.digest()
		if f.valid && next != f.digest {
			panic(search.Misuse("schedtest: stale fragment, missing Invalidate"))
		}
		f.digest = next
		f.valid = true
	}
	s.key.Number(f.digest)
}

// Enter schedules a native call and keeps its arguments in the snapshot
// until the call returns, including while it waits on a native condition.
// Use defer a.Enter(label, encode)() at the start of the wrapper. The
// encoder runs on the actor before it parks. It may be nil for a call
// without arguments.
func (a *Actor) Enter(label string, encode func(*State)) func() {
	site := callerSite(1)
	parent := a.call.Load()
	if a.runOwner.State != nil {
		// Share the search's encoding so nested fragments use exact IDs
		// and audits like the rest of the snapshot.
		var args State
		if s := a.runOwner.scratch; s != nil {
			args.encoding = s.encoding
		}
		if encode != nil {
			encode(&args)
		}
		a.call.Store(&nativeCall{site: site, parent: parent, label: label, args: args.key.Bytes})
	}
	if a.choose(label, 1, site) < 0 {
		a.call.Store(parent)
		a.exit()
	}
	return func() { a.call.Store(parent) }
}

// nativeCall keeps the site, arguments and enclosing call visible while a native
// method blocks.
type nativeCall struct {
	site   uintptr
	parent *nativeCall
	label  string
	args   []byte
}
