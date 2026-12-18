package schedtest

import (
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
)

// backing describes storage behind a Go handle. A channel element or map value
// occupies one packed word even when it has several fields.
type backing struct {
	types.Type
	kind storageKind
	elem types.Type
}

// backingStore allocates n words and records how to trace their contents.
// Identical element types share one backing so they get one layout ID.
func (v *Executor) backingStore(n int64, kind storageKind, elem types.Type) int64 {
	key := backing{opaque, kind, elem}
	if v.backings == nil {
		v.backings = map[backing]*backing{}
	}
	typ := v.backings[key]
	if typ == nil {
		canon := backing{opaque, kind, v.canonical(elem)}
		typ = v.backings[canon]
		if typ == nil {
			typ = &canon
			v.backings[canon] = typ
		}
		v.backings[key] = typ
	}
	return v.allocate(n, typ)
}

// cells lists the backing words that may hold references. Range keeps
// the original keys, which must be scalars. Only its map handle moves.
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
	for i := 1; i < len(orig); i += 2 {
		if next := g.value(b.elem, orig[i]); next != orig[i] {
			if pairs == nil {
				pairs = slices.Clone(orig)
			}
			pairs[i] = next
		}
	}
	if pairs == nil {
		return id
	}
	return g.pack(pairs...)
}
