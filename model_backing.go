package schedtest

import (
	"cmp"
	"go/types"
	"slices"
)

var anyType = types.Universe.Lookup("any").Type()

// Opaque backing words can contain machine-local tuple IDs. Keep them
// out of comparisons of scalar Go fields between independently interned heaps.
var opaque = types.NewPointer(types.Typ[types.Int64])

// storageKind identifies the layout the collector must use for a backing
// store.
type storageKind uint8

const (
	queueStorage storageKind = iota
	mapStorage
	iteratorStorage
	contextStorage
	errorStorage
	keysStorage // the keys a range saved from a map with address keys
)

// backing describes storage behind a Go handle. A channel element or map value
// occupies one packed word even when it has several fields. A map with
// pointer or channel keys records the key type, so the collector relocates
// its keys.
type backing struct {
	types.Type
	kind storageKind
	elem types.Type
	key  types.Type
}

// backingStore allocates n words and records how to trace their contents.
func (v *Executor) backingStore(n int64, kind storageKind, elem types.Type) int64 {
	return v.allocate(n, v.backingType(kind, elem, nil))
}

// backingType returns the backing for kind, elem and key. Identical
// types share one backing so they get one layout ID.
func (v *Executor) backingType(kind storageKind, elem, key types.Type) *backing {
	k := backing{opaque, kind, elem, key}
	if v.backings == nil {
		v.backings = map[backing]*backing{}
	}
	typ := v.backings[k]
	if typ == nil {
		canon := backing{opaque, kind, v.canonical(elem), v.canonical(key)}
		typ = v.backings[canon]
		if typ == nil {
			typ = &canon
			v.backings[canon] = typ
		}
		v.backings[k] = typ
	}
	return typ
}

// mapStore allocates the handle of a new map of type t.
func (v *Executor) mapStore(t *types.Map) int64 {
	var key types.Type
	if addressKey(t.Key()) {
		key = t.Key()
	}
	return v.allocate(1, v.backingType(mapStorage, t.Elem(), key))
}

// cells lists the backing words that may hold references. Range keeps
// the original keys, which move only for address keys.
func (b *backing) cells(n int64, visit func(int64, types.Type)) {
	switch b.kind {
	case queueStorage:
		for i := int64(3); i < n; i++ {
			visit(i, b)
		}
	case mapStorage:
		visit(0, b)
	case iteratorStorage:
		visit(0, opaque)
		if b.elem != nil {
			visit(1, b.elem)
		}
	case errorStorage:
		for i := int64(2); i < n; i++ {
			visit(i, anyType)
		}
	case contextStorage:
		// A parent is always a built-in context address. Calls into
		// package context reject a boxed scenario context as parent.
		visit(ctxParent, opaque)
		visit(ctxDone, opaque)
		visit(ctxNext, opaque)
		visit(ctxKey, anyType)
		visit(ctxValue, anyType)
		visit(ctxCause, anyType)
		visit(ctxTimeoutCause, anyType)
	}
}

// packed relocates references inside a packed channel element or map value.
func (g *collector) packed(b *backing, id int64) int64 {
	if id == 0 {
		return 0
	}
	if b.kind == queueStorage {
		return g.value(b.elem, id)
	}
	orig := g.values[id]
	var pairs []int64
	set := func(i int, next int64) {
		if next != orig[i] {
			if pairs == nil {
				pairs = slices.Clone(orig)
			}
			pairs[i] = next
		}
	}
	if b.kind == keysStorage {
		// Range walks the saved keys by position, so they keep their order.
		for i, key := range orig {
			set(i, g.word(g.wordKind(b.elem), b.elem, key))
		}
	} else {
		for i := 1; i < len(orig); i += 2 {
			set(i, g.value(b.elem, orig[i]))
		}
		if b.key != nil {
			for i := 0; i < len(orig); i += 2 {
				set(i, g.word(g.wordKind(b.key), b.key, orig[i]))
			}
			if pairs != nil {
				// Moved keys change their order, and lookups search
				// the entries by key.
				sortPairs(pairs)
			}
		}
	}
	if pairs == nil {
		return id
	}
	return g.pack(pairs...)
}

// sortPairs sorts key/value pairs by key address.
func sortPairs(pairs []int64) {
	// Values can move even if every key kept its place.
	i := 2
	for i < len(pairs) && pairs[i-2] <= pairs[i] {
		i += 2
	}
	if i >= len(pairs) {
		return
	}
	entries := make([][2]int64, len(pairs)/2)
	for i := range entries {
		entries[i] = [2]int64{pairs[2*i], pairs[2*i+1]}
	}
	slices.SortFunc(entries, func(a, b [2]int64) int { return cmp.Compare(a[0], b[0]) })
	for i, e := range entries {
		pairs[2*i], pairs[2*i+1] = e[0], e[1]
	}
}
