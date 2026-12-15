package schedtest

import "hash/maphash"

// Encoder appends the values that identify a state. Write them in the same
// order on every call.
type Encoder interface {
	EncodeState(*State)
}

// Int appends an integer to the state.
func (s *State) Int(x int) { s.number(uint64(x)) }

// Bool appends a boolean to the state.
func (s *State) Bool(x bool) { s.buf = append(s.buf, byteBool(x)) }

// String appends a length-prefixed string to the state.
func (s *State) String(x string) { s.str(x) }

// Track adds private locals to the state key. Call it once before the first
// step. Only the actor may change these values, and only between steps.
// Include any data that can change while the actor waits in Run.State.
func (a *Actor) Track(f Encoder) {
	if f == nil || a.frame != nil {
		panic("schedtest: expected one actor frame")
	}
	a.frame = &trackedFrame{encoder: f}
}

type trackedFrame struct {
	encoder Encoder
	scratch State
}

// Each parked actor contributes the same digest until it runs again.
func (f *trackedFrame) snapshot() uint64 {
	f.scratch.reset()
	f.encoder.EncodeState(&f.scratch)
	return maphash.Bytes(seed, f.scratch.buf)
}
