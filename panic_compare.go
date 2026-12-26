package schedtest

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"os"
	"reflect"
	"runtime"
	"slices"

	"github.com/loov/schedtest/internal/statekey"
)

var errPanicComparison = errors.New("schedtest: cannot compare panic values")

// A panic can contain a graph, for example errors.Join(e, e). Match
// references in both directions so neither run can collapse two nodes.
// Repeated references also terminate cycles.
type panicRef struct {
	typ              reflect.Type
	ptr              uintptr
	length, capacity int
}

func panicReference(v reflect.Value) panicRef {
	r := panicRef{typ: v.Type(), ptr: v.Pointer()}
	if v.Kind() == reflect.Slice {
		r.length, r.capacity = v.Len(), v.Cap()
	}
	return r
}

// All views into overlapping storage must move by the same offset.
// Check both directions to catch both splitting and joining arrays.
// Track ranges rather than recording one pointer for each slice element.
func consistentStorage(refs map[panicRef]panicRef) bool {
	type span struct{ start, end, delta uintptr }
	var spans []span
	for from, to := range refs {
		var n uintptr
		switch from.typ.Kind() {
		case reflect.Slice:
			n = uintptr(from.capacity) * from.typ.Elem().Size()
		case reflect.Pointer:
			n = from.typ.Elem().Size()
		}
		if n > 0 {
			spans = append(spans, span{from.ptr, from.ptr + n, to.ptr - from.ptr})
		}
	}
	slices.SortFunc(spans, func(a, b span) int { return cmp.Compare(a.start, b.start) })
	var end, delta uintptr
	for _, s := range spans {
		if s.start < end && s.delta != delta {
			return false
		}
		end, delta = max(end, s.end), s.delta
	}
	return true
}

func sentinelPointer(r panicRef) bool {
	is := func(e error) bool {
		v := reflect.ValueOf(e)
		return v.Type() == r.typ && v.Pointer() == r.ptr
	}
	if is(context.Canceled) || is(context.DeadlineExceeded) || is(os.ErrDeadlineExceeded) {
		return true
	}
	for _, e := range hostSentinels {
		if is(e) {
			return true
		}
	}
	return false
}

// Only a non-nil pointer can compare structurally equal to a different
// Go map key. Interface keys can hide pointers in structs or arrays.
func pointerKey(v reflect.Value) bool {
	switch v.Kind() {
	case reflect.Pointer:
		return !v.IsNil()
	case reflect.Interface:
		return pointerKey(v.Elem())
	case reflect.Array:
		for i := range v.Len() {
			if pointerKey(v.Index(i)) {
				return true
			}
		}
	case reflect.Struct:
		for i := range v.NumField() {
			if pointerKey(v.Field(i)) {
				return true
			}
		}
	}
	return false
}

// comparePanics distinguishes a definite mismatch from a value that
// cannot be compared, even when nested in a map or slice. Never call a
// method on the recovered value.
func comparePanics(a, b any) (bool, error) {
	left, right := make(map[panicRef]panicRef), make(map[panicRef]panicRef)
	var unknown bool
	var equal func(reflect.Value, reflect.Value) bool
	// Pointer keys may have been allocated independently on each run.
	// Try each candidate with a private set of bindings. Never commit
	// to an arbitrary pairing, even when the entries print alike.
	trials := 1 << 16
	matchEntry := func(key, x, y reflect.Value) (match, ambiguous bool) {
		beforeL, beforeR, beforeUnknown := left, right, unknown
		var foundL, foundR map[panicRef]panicRef
		var foundUnknown bool
		value := x.MapIndex(key)
		keys := y.MapRange()
		for keys.Next() {
			if x.MapIndex(keys.Key()).IsValid() {
				continue // already matched directly
			}
			if trials == 0 {
				return false, true
			}
			trials--
			left, right = maps.Clone(beforeL), maps.Clone(beforeR)
			match = equal(key, keys.Key()) && equal(value, keys.Value())
			l, r, uncertain := left, right, unknown
			left, right, unknown = beforeL, beforeR, beforeUnknown
			if match {
				if foundL != nil {
					return false, true
				}
				foundL, foundR, foundUnknown = l, r, uncertain
			}
		}
		if foundL == nil {
			return false, false
		}
		left, right, unknown = foundL, foundR, foundUnknown
		return true, false
	}
	equal = func(x, y reflect.Value) bool {
		if !x.IsValid() || !y.IsValid() {
			return x.IsValid() == y.IsValid()
		}
		if x.Type() != y.Type() {
			return false
		}
		switch x.Kind() {
		case reflect.Map, reflect.Slice, reflect.Pointer:
			if x.IsNil() || y.IsNil() {
				return x.IsNil() == y.IsNil()
			}
			if x.Kind() == reflect.Slice {
				if x.Len() != y.Len() || x.Cap() != y.Cap() {
					return false
				}
				if x.Cap() == 0 || x.Type().Elem().Size() == 0 {
					return true
				}
			}
			l, r := panicReference(x), panicReference(y)
			// Named map conversions share storage. Only ignore the name
			// here, since different error types can unwrap differently.
			if x.Kind() == reflect.Map {
				l.typ = reflect.MapOf(x.Type().Key(), x.Type().Elem())
				r.typ = l.typ
			}
			if prev, seen := left[l]; seen {
				return prev == r
			}
			if _, seen := right[r]; seen {
				return false
			}
			if x.Kind() == reflect.Pointer && l != r {
				if sentinelPointer(l) || sentinelPointer(r) {
					return false
				}
				// A private sentinel can itself be a wrapper. Still walk
				// the graph since another difference proves a mismatch.
				if l.typ == plainErrorType || l.typ.Implements(reflect.TypeFor[error]()) &&
					(l.typ.Implements(reflect.TypeFor[interface{ Unwrap() error }]()) ||
						l.typ.Implements(reflect.TypeFor[interface{ Unwrap() []error }]())) {
					unknown = true
				}
			}
			left[l], right[r] = r, l
		}
		switch x.Kind() {
		case reflect.Pointer, reflect.Interface:
			return equal(x.Elem(), y.Elem())
		case reflect.Struct:
			// Runtime errors carry type descriptors whose pointer identity
			// matters. Never descend into the runtime's private type graph.
			if x.Type() == reflect.TypeFor[runtime.TypeAssertionError]() || x.Type().PkgPath() == "internal/runtime/maps" && x.Comparable() && y.Comparable() {
				return x.Equal(y)
			}
			for i := range x.NumField() {
				if !equal(x.Field(i), y.Field(i)) {
					return false
				}
			}
		case reflect.Slice, reflect.Array:
			if x.Kind() == reflect.Slice {
				// A caller can reslice a recovered value up to capacity.
				x, y = x.Slice(0, x.Cap()), y.Slice(0, y.Cap())
			}
			for i := range x.Len() {
				if !equal(x.Index(i), y.Index(i)) {
					return false
				}
			}
		case reflect.Map:
			if x.Len() != y.Len() {
				return false
			}
			// Bind all shared keys before trying fresh pointers. Otherwise
			// iteration order can make a unique match look ambiguous.
			var missing []reflect.Value
			it := x.MapRange()
			for it.Next() {
				key := it.Key()
				if !key.Equal(key) {
					unknown = true
					continue
				}
				value := y.MapIndex(key)
				if !value.IsValid() {
					if !pointerKey(key) {
						return false
					}
					missing = append(missing, key)
					continue
				}
				// MapIndex finds equal keys even if their zero signs
				// differ. Only those keys need a scan of the other map.
				other := key
				if statekey.SignsValue(key) != "" {
					keys := y.MapRange()
					for keys.Next() {
						if key.Equal(keys.Key()) {
							other = keys.Key()
							break
						}
					}
				}
				// Bind pointer keys too. They can alias the values.
				if !equal(key, other) || !equal(it.Value(), value) {
					return false
				}
			}
			// A unique match can disambiguate another entry by binding
			// a pointer in its value. Stop when no more keys resolve.
			for len(missing) > 0 {
				retry := missing[:0]
				for _, key := range missing {
					match, ambiguous := matchEntry(key, x, y)
					if ambiguous {
						retry = append(retry, key)
					} else if !match {
						return false
					}
				}
				if len(retry) == len(missing) {
					unknown = true
					break
				}
				missing = retry
			}
		case reflect.Func:
			if x.IsNil() || y.IsNil() {
				return x.IsNil() == y.IsNil()
			}
			unknown = true
		default:
			if !x.Equal(x) || !y.Equal(y) {
				unknown = true
				break
			}
			return x.Equal(y) && statekey.SignsValue(x) == statekey.SignsValue(y)
		}
		return true
	}
	if !equal(reflect.ValueOf(a), reflect.ValueOf(b)) || !consistentStorage(left) || !consistentStorage(right) {
		return false, nil
	}
	if unknown {
		return false, errPanicComparison
	}
	return true, nil
}

// fmt follows maps and slices recursively. Nested pointers can also
// recurse through Error methods, as when a Join wraps itself.
func recursiveValue(v reflect.Value, active map[panicRef]bool) bool {
	switch v.Kind() {
	case reflect.Map, reflect.Slice, reflect.Pointer:
		if v.Kind() == reflect.Pointer {
			if v.IsNil() || !v.Type().Implements(reflect.TypeFor[error]()) {
				return false
			}
		} else if v.Len() == 0 {
			return false
		}
		key := panicReference(v)
		if active[key] {
			return true
		}
		active[key] = true
		defer delete(active, key)
	}
	switch v.Kind() {
	case reflect.Interface, reflect.Pointer:
		return recursiveValue(v.Elem(), active)
	case reflect.Map:
		it := v.MapRange()
		for it.Next() {
			if recursiveValue(it.Key(), active) || recursiveValue(it.Value(), active) {
				return true
			}
		}
	case reflect.Slice, reflect.Array:
		for i := range v.Len() {
			if recursiveValue(v.Index(i), active) {
				return true
			}
		}
	case reflect.Struct:
		for i := range v.NumField() {
			if recursiveValue(v.Field(i), active) {
				return true
			}
		}
	}
	return false
}
