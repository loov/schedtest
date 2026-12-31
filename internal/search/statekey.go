package search

import (
	"encoding/binary"
	"fmt"
	"hash/maphash"
	"reflect"
	"slices"
	"strings"
)

var Seed = maphash.MakeSeed()

// StateKey encodes a native snapshot or checkpoint key. Each position
// caches its field selection for subsequent encodings of the same type.
type StateKey struct {
	Bytes []byte
	slots []slot
	index int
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
func (s *StateKey) Add(name string, value any, omit ...string) {
	s.String(name)
	v := reflect.ValueOf(value)
	if v.Kind() == reflect.Pointer {
		v = v.Elem()
	}
	if !v.IsValid() {
		panic(Misuse("schedtest: nil state value at " + name))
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
				panic(Misuse(fmt.Sprintf("schedtest: omitted path %q not found in %s at %s", path, v.Type(), name)))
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
func (s *StateKey) Number(x uint64) {
	s.Bytes = binary.LittleEndian.AppendUint64(s.Bytes, x)
}

// str writes the byte length before the string so adjacent values remain
// distinguishable.
func (s *StateKey) String(x string) {
	s.Number(uint64(len(x)))
	s.Bytes = append(s.Bytes, x...)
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
func (s *StateKey) value(name string, p *plan, v reflect.Value, omit []string) {
	s.Bytes = append(s.Bytes, byte(v.Kind()))
	switch v.Kind() {
	case reflect.Bool:
		s.Bytes = append(s.Bytes, byteBool(v.Bool()))
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		s.Number(uint64(v.Int()))
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		s.Number(v.Uint())
	case reflect.String:
		s.String(v.String())
	case reflect.Slice, reflect.Array:
		if v.Kind() == reflect.Slice && v.IsNil() {
			s.Number(0)
			return
		}
		if v.Kind() == reflect.Slice {
			s.Number(uint64(v.Cap()) + 1)
		}
		s.Number(uint64(v.Len()) + 1)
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
		panic(Misuse(fmt.Sprintf("schedtest: cannot hash %s (%s), provide a stable representation", name, v.Kind())))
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
func (s *StateKey) Reset() {
	s.index = 0
	s.Bytes = s.Bytes[:0]
}
