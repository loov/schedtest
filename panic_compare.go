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
		case reflect.UnsafePointer:
			n = 1 // of unknown size, but it moves with what it points into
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

// Only a non-nil pointer or channel can stand for a different Go map key in
// the other run. Interface keys can hide pointers in structs or arrays.
func pointerKey(v reflect.Value) bool {
	switch v.Kind() {
	case reflect.Pointer, reflect.Chan, reflect.UnsafePointer:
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

func comparePanics(a, b any) (bool, error) {
	return compareValues(a, b, errPanicComparison)
}

// compareValues distinguishes a definite mismatch from a value that
// cannot be compared, even when nested in a map or slice. Never call a
// method on a recovered value or failure cause.
func compareValues(a, b any, inconclusive error) (bool, error) {
	type entry struct{ key, x, y reflect.Value }
	type graph struct {
		left, right map[panicRef]panicRef
		pending     []entry
		unknown     bool
	}
	g := graph{left: make(map[panicRef]panicRef), right: make(map[panicRef]panicRef)}
	var equal func(reflect.Value, reflect.Value) bool
	// Pointer keys may have been allocated independently on each run.
	// Try each candidate with a private set of bindings. Never commit
	// to an arbitrary pairing, even when the entries print alike.
	trials := 1 << 16
	matchEntry := func(e entry) bool {
		before := g
		var found graph
		value := e.x.MapIndex(e.key)
		keys := e.y.MapRange()
		for keys.Next() {
			if !keys.Key().Equal(keys.Key()) || e.x.MapIndex(keys.Key()).IsValid() {
				continue // unmatchable or already matched directly
			}
			if trials == 0 {
				g.unknown = true
				return true
			}
			trials--
			g = graph{left: maps.Clone(before.left), right: maps.Clone(before.right)}
			match := equal(e.key, keys.Key()) && equal(value, keys.Value())
			candidate := g
			g = before
			if match {
				if found.left != nil {
					g.pending = append(g.pending, e)
					return true
				}
				found = candidate
			}
		}
		if found.left == nil {
			return false
		}
		g.left, g.right = found.left, found.right
		g.unknown = g.unknown || found.unknown
		g.pending = append(g.pending, found.pending...)
		return true
	}
	equal = func(x, y reflect.Value) bool {
		if !x.IsValid() || !y.IsValid() {
			return x.IsValid() == y.IsValid()
		}
		if x.Type() != y.Type() {
			return false
		}
		switch x.Kind() {
		case reflect.Map, reflect.Slice, reflect.Pointer, reflect.Chan, reflect.UnsafePointer:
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
			if x.Kind() == reflect.Chan && (x.Len() != y.Len() || x.Cap() != y.Cap()) {
				return false
			}
			l, r := panicReference(x), panicReference(y)
			// Named map conversions share storage. Only ignore the name
			// here, since different error types can unwrap differently.
			if x.Kind() == reflect.Map {
				l.typ = reflect.MapOf(x.Type().Key(), x.Type().Elem())
				r.typ = l.typ
			}
			// Conversions of a channel to another direction or name share it too.
			if x.Kind() == reflect.Chan {
				l.typ = reflect.ChanOf(reflect.BothDir, x.Type().Elem())
				r.typ = l.typ
			}
			if prev, seen := g.left[l]; seen {
				return prev == r
			}
			if _, seen := g.right[r]; seen {
				return false
			}
			if x.Kind() == reflect.Pointer && l != r {
				if sentinelPointer(l) || sentinelPointer(r) {
					return false
				}
				// Any error pointer could be a private sentinel. Still walk
				// the graph since another difference proves a mismatch.
				if l.typ.Implements(reflect.TypeFor[error]()) {
					g.unknown = true
				}
			}
			// Reading a buffer would change it, and nothing tells what an
			// unsafe.Pointer refers to. Two runs can also allocate them anew.
			if (x.Kind() == reflect.Chan || x.Kind() == reflect.UnsafePointer) && l != r {
				g.unknown = true
			}
			g.left[l], g.right[r] = r, l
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
			nanKeys := 0
			it := x.MapRange()
			for it.Next() {
				key := it.Key()
				if !key.Equal(key) {
					nanKeys++
					g.unknown = true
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
			// A NaN key cannot account for an ordinary key on the other side.
			if nanKeys > 0 {
				for keys := y.MapRange(); keys.Next(); {
					if !keys.Key().Equal(keys.Key()) {
						nanKeys--
					}
				}
				if nanKeys != 0 {
					return false
				}
			}
			for _, key := range missing {
				if !matchEntry(entry{key, x, y}) {
					return false
				}
			}
		case reflect.Func:
			if x.IsNil() || y.IsNil() {
				return x.IsNil() == y.IsNil()
			}
			g.unknown = true
		case reflect.Chan, reflect.UnsafePointer:
			// The references above say all there is to know.
		default:
			if !x.Equal(x) || !y.Equal(y) {
				g.unknown = true
				break
			}
			// The kinds left hold plain values.
			return x.Equal(y) && statekey.SignsValue(x) == statekey.SignsValue(y)
		}
		return true
	}
	if !equal(reflect.ValueOf(a), reflect.ValueOf(b)) {
		return false, nil
	}
	// A sibling anywhere in the graph can bind a pointer that
	// disambiguates a key. Retry while we can resolve more entries.
	for len(g.pending) > 0 {
		work, bound := g.pending, len(g.left)
		g.pending = nil
		for _, e := range work {
			if !matchEntry(e) {
				return false, nil
			}
		}
		if len(g.left) == bound {
			break
		}
	}
	if !consistentStorage(g.left) || !consistentStorage(g.right) {
		return false, nil
	}
	if g.unknown || len(g.pending) != 0 {
		return false, inconclusive
	}
	return true, nil
}

// fmt follows maps and slices recursively. Nested pointers can also
// recurse through Error methods, as when a Join wraps itself.
// Count visits, including repeated subtrees. A shared acyclic graph
// can expand exponentially even though only a few objects are live.
type formatWalk struct {
	active        map[panicRef]bool
	left, longest int
}

func (w *formatWalk) unsafe(v reflect.Value) bool {
	w.left--
	if v.Kind() == reflect.String {
		// Allow one full message. Charge all other string bytes,
		// including repeated references, regardless of visit order.
		w.left -= min(w.longest, v.Len())
		w.longest = max(w.longest, v.Len())
	}
	if w.left < 0 {
		return true
	}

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
		if w.active[key] {
			return true
		}
		w.active[key] = true
		defer delete(w.active, key)
	}
	switch v.Kind() {
	case reflect.Interface, reflect.Pointer:
		return w.unsafe(v.Elem())
	case reflect.Map:
		it := v.MapRange()
		for it.Next() {
			if w.unsafe(it.Key()) || w.unsafe(it.Value()) {
				return true
			}
		}
	case reflect.Slice, reflect.Array:
		for i := range v.Len() {
			if w.unsafe(v.Index(i)) {
				return true
			}
		}
	case reflect.Struct:
		for i := range v.NumField() {
			if w.unsafe(v.Field(i)) {
				return true
			}
		}
	}
	return false
}
