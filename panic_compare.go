package schedtest

import (
	"context"
	"errors"
	"os"
	"reflect"
	"runtime"

	"github.com/loov/schedtest/internal/statekey"
)

var errPanicComparison = errors.New("schedtest: cannot compare panic values")

// A panic can contain a graph, for example errors.Join(e, e). Match
// references in both directions so neither run can collapse two nodes.
// Repeated references also terminate cycles.
type panicRef struct {
	typ    reflect.Type
	ptr    uintptr
	length int
}

func panicReference(v reflect.Value) panicRef {
	r := panicRef{typ: v.Type(), ptr: v.Pointer()}
	if v.Kind() == reflect.Slice {
		r.length = v.Len()
	}
	return r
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

// comparePanics distinguishes a definite mismatch from a value that
// cannot be compared, even when nested in a map or slice. Never call a
// method on the recovered value.
func comparePanics(a, b any) (bool, error) {
	left, right := make(map[panicRef]panicRef), make(map[panicRef]panicRef)
	var unknown bool
	var equal func(reflect.Value, reflect.Value) bool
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
			l, r := panicReference(x), panicReference(y)
			if prev, seen := left[l]; seen {
				return prev == r
			}
			if _, seen := right[r]; seen {
				return false
			}
			if x.Kind() == reflect.Pointer && l != r && (sentinelPointer(l) || sentinelPointer(r)) {
				return false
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
			if x.Len() != y.Len() {
				return false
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
			it := x.MapRange()
			for it.Next() {
				key := it.Key()
				if !key.Equal(key) {
					unknown = true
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
				if !equal(key, other) || !equal(it.Value(), y.MapIndex(key)) {
					return false
				}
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
	if !equal(reflect.ValueOf(a), reflect.ValueOf(b)) {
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
