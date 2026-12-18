package schedtest

import (
	"reflect"
	"slices"
)

// TrackArray registers a fixed array as a tree of component IDs. Changing
// one element updates only the nodes between that leaf and the root.
// Elem must not hold floats or interfaces, which can be unequal to
// themselves.
func TrackArray[Elem comparable](j *Journal, data []Elem) {
	if len(data) == 0 {
		panic("schedtest: expected a nonempty array")
	}
	checkSelfEqual(reflect.TypeFor[Elem]())
	a := &arrayStore[Elem]{data: data}
	a.base = a.scan(0, len(data))
	a.root = a.base
	j.parts = append(j.parts, part{
		intern: func() uint32 { return a.scan(0, len(data)) ^ a.base },
		restore: func(id uint32) {
			root := id ^ a.base
			a.restore(0, len(data), a.root, root)
			a.root = root
		},
		touch:   func(i int) { a.dirty = append(a.dirty, i) },
		refresh: a.refresh,
	})
	j.ids = append(j.ids, 0)
}

// Touch marks an index changed by ApplyTracked. Call it for every changed
// index in the field, or skip all calls for that field to rescan it.
func (j *Journal) Touch(field, index int) {
	if j != nil && j.parts[field].touch != nil {
		j.parts[field].touch(index)
	}
}

// dictionary assigns dense IDs to distinct values and keeps the values for
// rollback.
type dictionary[T comparable] struct {
	ids    map[T]uint32
	values []T
}

// intern returns the existing ID for value or appends it to the restore table.
// A value unequal to itself, such as a NaN, would get a new ID on every call,
// so TrackPart and TrackArray reject types that can hold one.
func (d *dictionary[T]) intern(value T) uint32 {
	// Flags and short-lived frames often have only two distinct values.
	// Keep them in the restore slice until a lookup table pays for itself.
	const small = 4
	if d.ids == nil {
		for i := range d.values {
			if d.values[i] == value {
				return uint32(i)
			}
		}
		if len(d.values) == small {
			d.ids = make(map[T]uint32)
			for i, v := range d.values {
				d.ids[v] = uint32(i)
			}
		}
	} else if id, ok := d.ids[value]; ok {
		return id
	}
	if uint64(len(d.values)) >= 1<<32 {
		panic("schedtest: compact part exhausted")
	}
	id := uint32(len(d.values))
	if d.ids != nil {
		d.ids[value] = id
	}
	d.values = append(d.values, value)
	return id
}

// pair identifies the left and right children of an array node.
type pair [2]uint32

// arrayStore tracks one array as a tree of interned elements and child pairs.
type arrayStore[T comparable] struct {
	data       []T
	leaves     dictionary[T]
	nodes      dictionary[pair]
	base, root uint32
	dirty      []int
}

// scan returns the subtree ID for data[lo:hi] by reading every element.
func (a *arrayStore[T]) scan(lo, hi int) uint32 {
	if hi-lo == 1 {
		return a.leaves.intern(a.data[lo])
	}
	mid := (lo + hi) / 2
	return a.nodes.intern(pair{a.scan(lo, mid), a.scan(mid, hi)})
}

// update rebuilds the path to index and reuses the untouched sibling at each
// level.
func (a *arrayStore[T]) update(lo, hi int, id uint32, index int) uint32 {
	if hi-lo == 1 {
		return a.leaves.intern(a.data[lo])
	}
	mid := (lo + hi) / 2
	node := a.nodes.values[id]
	if index < mid {
		node[0] = a.update(lo, mid, node[0], index)
	} else {
		node[1] = a.update(mid, hi, node[1], index)
	}
	return a.nodes.intern(node)
}

// refresh applies pending index writes or rescans the array if none were
// recorded. The initial root maps to zero.
func (a *arrayStore[T]) refresh() uint32 {
	if len(a.dirty) == 0 {
		a.root = a.scan(0, len(a.data))
	}
	// Updates read the current data, so one rebuild per index suffices.
	slices.Sort(a.dirty)
	a.dirty = slices.Compact(a.dirty)
	for _, index := range a.dirty {
		if index < 0 || index >= len(a.data) {
			panic("schedtest: invalid array index")
		}
		a.root = a.update(0, len(a.data), a.root, index)
	}
	a.dirty = a.dirty[:0]
	return a.root ^ a.base
}

// restore copies back only the leaves that differ between the two roots.
func (a *arrayStore[T]) restore(lo, hi int, old, next uint32) {
	if old == next {
		return
	}
	if hi-lo == 1 {
		a.data[lo] = a.leaves.values[next]
		return
	}
	mid := (lo + hi) / 2
	from, to := a.nodes.values[old], a.nodes.values[next]
	a.restore(lo, mid, from[0], to[0])
	a.restore(mid, hi, from[1], to[1])
}

// checkSelfEqual panics if a value of t can be unequal to itself, as a
// NaN is. Checking the type once keeps the comparison out of intern.
func checkSelfEqual(t reflect.Type) {
	if bad := unequalField(t); bad != nil {
		panic("schedtest: tracked type " + t.String() + " holds " + bad.String() + ", which can be unequal to itself, such as NaN")
	}
}

// unequalField returns the first float, complex or interface type in t.
func unequalField(t reflect.Type) reflect.Type {
	switch t.Kind() {
	case reflect.Float32, reflect.Float64, reflect.Complex64, reflect.Complex128, reflect.Interface:
		return t
	case reflect.Array:
		return unequalField(t.Elem())
	case reflect.Struct:
		for f := range t.Fields() {
			if bad := unequalField(f.Type); bad != nil {
				return bad
			}
		}
	}
	return nil
}
