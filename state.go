package schedtest

import (
	"encoding/binary"
	"fmt"
	"hash/maphash"
	"reflect"
	"slices"
	"strings"
	"sync"
)

var seed = maphash.MakeSeed()

// Locked holds mu while taking a native snapshot. Use the same mutex
// that protects the fields read by encode.
func Locked(mu sync.Locker, encode func(*State)) func(*State) {
	return func(s *State) {
		mu.Lock()
		defer mu.Unlock()
		encode(s)
	}
}

// State collects the values that identify a goroutine snapshot. Use it only
// in Scheduler.State. Omitting a value that affects later steps can hide
// failures. By default the search compares 64-bit fingerprints. Exact
// compares the encoded bytes.
type State struct {
	encoding
	gates map[gateKey]uint64
	buf   []byte
	slots []slot
	index int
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
	s.reset()
	s.number(uint64(len(r.locks)))
	for _, m := range r.locks {
		// Wait and Signal require the caller to own the lock.
		if m.owner == nil {
			s.Int(0)
		} else {
			s.Int(m.owner.id + 1)
		}
	}
	s.number(uint64(len(r.actors)))
	for _, a := range r.actors {
		for c := a.call.Load(); c != nil; c = c.parent {
			s.Bool(true)
			s.number(uint64(c.site))
			s.String(c.label)
			s.Int(len(c.args))
			s.buf = append(s.buf, c.args...)
		}
		s.Bool(false)
		switch {
		case a.finished():
			s.number(0)
		case a.variants == 0 && a.poll == nil:
			// A native wait may have started since the last scheduled gate.
			if a.frame != nil {
				s.number(2)
				s.number(a.frame.snapshot(s))
			} else {
				s.number(1)
			}
			s.number(s.gateID(a.offer))
		default:
			if a.code == 0 {
				a.code = s.gateID(a.offer)
			}
			s.number(a.code)
			s.number(a.digest)
			if a.timer != nil {
				s.number(uint64(a.timer.remaining()))
			}
			if a.cond != nil {
				s.Bool(a.cond.waiting[a.id])
			}
		}
	}
	encode(s)
	if s.profile != nil {
		s.profile.Snapshots++
		s.profile.Bytes += len(s.buf)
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
func (s *State) Add(name string, value any, omit ...string) {
	s.str(name)
	v := reflect.ValueOf(value)
	if v.Kind() == reflect.Pointer {
		v = v.Elem()
	}
	if !v.IsValid() {
		panic(misuse("schedtest: nil state value at " + name))
	}
	i := s.index
	s.index++
	if i == len(s.slots) {
		s.slots = append(s.slots, slot{})
	}
	c := &s.slots[i]
	if c.typ != v.Type() || !slices.Equal(c.omit, omit) {
		for _, path := range omit {
			if !hasPath(v.Type(), path) {
				panic(misuse(fmt.Sprintf("schedtest: omitted path %q not found in %s at %s", path, v.Type(), name)))
			}
		}
		*c = slot{v.Type(), slices.Clone(omit), compile(v.Type(), "", omit)}
	}
	s.value(name, c.p, v, omit)
}

// hasPath reports whether an omitted path names a field reachable through
// structs and, after [], slice or array elements, as compile spells it.
// compile omits only fields, so a path ending in [] names nothing.
func hasPath(t reflect.Type, path string) bool {
	if strings.HasSuffix(path, "[]") {
		return false
	}
	first := true
	for seg := range strings.SplitSeq(path, ".") {
		name, elems := seg, 0
		for strings.HasSuffix(name, "[]") {
			name, elems = name[:len(name)-2], elems+1
		}
		if name == "" && (!first || elems == 0) {
			return false
		}
		first = false
		if name != "" {
			if t.Kind() != reflect.Struct {
				return false
			}
			f, ok := t.FieldByName(name)
			// FieldByName also finds promoted fields. compile does not.
			if !ok || len(f.Index) != 1 {
				return false
			}
			t = f.Type
		}
		for range elems {
			if t.Kind() != reflect.Slice && t.Kind() != reflect.Array {
				return false
			}
			t = t.Elem()
		}
	}
	return true
}

// number appends a word in little-endian order.
func (s *State) number(x uint64) {
	s.buf = binary.LittleEndian.AppendUint64(s.buf, x)
}

// str writes the byte length before the string so adjacent values remain
// distinguishable.
func (s *State) str(x string) {
	s.number(uint64(len(x)))
	s.buf = append(s.buf, x...)
}

// slot caches type information for one Add position. Values cannot cross
// synctest bubbles.
type slot struct {
	typ  reflect.Type
	omit []string
	p    *plan
}

// plan caches how to encode a Go value at one position in a snapshot.
type plan struct {
	path   string
	fields []field
	elem   *plan
}

// field pairs a struct field index with the plan for its value.
type field struct {
	i int
	p *plan
}

// compile selects the fields to encode for a type after applying omitted
// paths.
func compile(t reflect.Type, path string, omit []string) *plan {
	p := &plan{path: path}
	if t.Kind() == reflect.Struct {
		if path != "" {
			path += "."
		}
		for i := range t.NumField() {
			f := t.Field(i)
			q := path + f.Name
			if !slices.Contains(omit, q) {
				p.fields = append(p.fields, field{i, compile(f.Type, q, omit)})
			}
		}
	}
	return p
}

// value appends a value according to its cached plan, descending into
// composite values.
func (s *State) value(name string, p *plan, v reflect.Value, omit []string) {
	s.buf = append(s.buf, byte(v.Kind()))
	switch v.Kind() {
	case reflect.Bool:
		s.buf = append(s.buf, byteBool(v.Bool()))
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		s.number(uint64(v.Int()))
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		s.number(v.Uint())
	case reflect.String:
		s.str(v.String())
	case reflect.Slice, reflect.Array:
		if v.Kind() == reflect.Slice && v.IsNil() {
			s.number(0)
			return
		}
		if v.Kind() == reflect.Slice {
			s.number(uint64(v.Cap()) + 1)
		}
		s.number(uint64(v.Len()) + 1)
		// A slice may contain its enclosing type. Compile one level at a
		// time so a finite tree does not require an infinite plan.
		if p.elem == nil && v.Len() != 0 {
			p.elem = compile(v.Type().Elem(), p.path+"[]", omit)
		}
		for i := range v.Len() {
			s.value(name, p.elem, v.Index(i), omit)
		}
	case reflect.Struct:
		for _, f := range p.fields {
			s.value(name, f.p, v.Field(f.i), omit)
		}
	default:
		path := p.path
		if path != "" && path[0] != '[' {
			name += "."
		}
		name += path
		panic(misuse(fmt.Sprintf("schedtest: cannot hash %s (%s), provide a stable representation", name, v.Kind())))
	}
}

// byteBool encodes true as one and false as zero.
func byteBool(x bool) byte {
	if x {
		return 1
	}
	return 0
}

// reset starts a new snapshot while retaining the encoding plans and buffer
// capacity.
func (s *State) reset() {
	s.index = 0
	s.buf = s.buf[:0]
}
