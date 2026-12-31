package native

import "github.com/loov/schedtest/internal/search"

// State collects the values that identify a goroutine snapshot. Use it only
// in Scheduler.State. Omitting a value that affects later steps can hide
// failures. By default the search compares 64-bit fingerprints. Exact
// compares the encoded bytes.
type State struct {
	encoding
	gates map[gateKey]uint64
	key   search.StateKey
}

// gateKey identifies the fixed parts of a parked offer. The frame, deadline
// and waiter bit can change independently.
type gateKey struct {
	label                string
	site                 uintptr
	variants, lock, cond int
	timer                bool
}

// gateID interns the fixed part of a parked operation for use in state keys.
func (s *State) gateID(o offer) uint64 {
	k := gateKey{label: o.label, site: o.site, variants: o.variants, timer: o.timer != nil}
	if o.lock != nil {
		k.lock = o.lock.id + 1
	}
	if o.cond != nil {
		k.cond = o.cond.id + 1
	}
	if id := s.gates[k]; id != 0 {
		return id
	}
	if s.gates == nil {
		s.gates = make(map[gateKey]uint64)
	}
	id := uint64(len(s.gates)) + 3 // 0..2 are done and native waits.
	s.gates[k] = id
	return id
}

// hash identifies the current native state using the run's encoder.
func (r *Scheduler) hash() uint64 { return r.hashWith(r.State) }

// hashWith combines the supplied encoding with actor readiness, tracked frames
// and synchronization state.
func (r *Scheduler) hashWith(encode func(*State)) uint64 {
	if r.scratch == nil {
		r.scratch = new(State)
	}
	s := r.scratch
	s.key.Reset()
	s.key.Number(uint64(len(r.locks)))
	for _, m := range r.locks {
		// Wait and Signal require the caller to own the lock.
		if m.owner == nil {
			s.Int(0)
		} else {
			s.Int(m.owner.id + 1)
		}
	}
	s.key.Number(uint64(len(r.actors)))
	for _, a := range r.actors {
		for c := a.call.Load(); c != nil; c = c.parent {
			s.Bool(true)
			s.key.Number(uint64(c.site))
			s.String(c.label)
			s.Int(len(c.args))
			s.key.Bytes = append(s.key.Bytes, c.args...)
		}
		s.Bool(false)
		switch {
		case a.finished():
			s.key.Number(0)
		case a.variants == 0 && a.poll == nil:
			// A native wait may have started since the last scheduled gate.
			if a.frame != nil {
				s.key.Number(2)
				s.key.Number(a.frame.snapshot(s))
			} else {
				s.key.Number(1)
			}
			s.key.Number(s.gateID(a.offer))
		default:
			if a.code == 0 {
				a.code = s.gateID(a.offer)
			}
			s.key.Number(a.code)
			s.key.Number(a.digest)
			if a.timer != nil {
				s.key.Number(uint64(a.timer.remaining()))
			}
			if a.cond != nil {
				s.Bool(a.cond.waiting[a.id])
			}
		}
	}
	encode(s)
	if s.profile != nil {
		s.profile.Snapshots++
		s.profile.Bytes += len(s.key.Bytes)
	}
	return s.digest()
}

// Add encodes a named value. Keep the name, type and call order stable
// across snapshots. Pass a pointer to inspect its target without copying
// it. Add follows no other pointers, so only a slice that contains
// itself, as in type T []T, can recurse forever.
//
// Add visits struct fields (including unexported ones), arrays, slices,
// strings, booleans and integers other than uintptr. It panics on
// unsupported types. For slices it includes capacity. Encode observable
// aliases and data beyond the slice length separately.
//
// To skip fields, pass paths relative to the value, as in s.Add("queue", q,
// "mu", "opts.Notify"). Use [] for elements, as in "readers[].lock". Add
// panics on a path that names no field, including one ending in []. Encode any omitted data that
// affects later steps separately.
func (s *State) Add(name string, value any, omit ...string) { s.key.Add(name, value, omit...) }
