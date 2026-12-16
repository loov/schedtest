package schedtest

import (
	"go/types"
	"slices"
)

var anyType = types.Universe.Lookup("any").Type()

type storageKind uint8

const (
	queueStorage storageKind = iota
	mapStorage
	iteratorStorage
	contextStorage
	errorStorage
)

// Backing stores have a word layout distinct from the user-visible Go
// handle. A channel element or map value occupies one packed word even
// when its Go type has several fields.
type backing struct {
	types.Type
	kind storageKind
	elem types.Type
}

func (v *Executor) backingStore(n int64, kind storageKind, elem types.Type) int64 {
	key := backing{opaque, kind, elem}
	if v.backings == nil {
		v.backings = map[backing]*backing{}
	}
	typ := v.backings[key]
	if typ == nil {
		typ = &key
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
		visit(ctxParent, opaque)
		visit(ctxDone, opaque)
		visit(ctxNext, opaque)
		visit(ctxKey, anyType)
		visit(ctxValue, anyType)
		visit(ctxCause, anyType)
		visit(ctxTimeoutCause, anyType)
	}
}

func (g *collector) packed(b *backing, id int64) int64 {
	if id == 0 {
		return 0
	}
	if b.kind == queueStorage {
		return g.value(b.elem, id)
	}
	pairs := slices.Clone(g.values[id])
	for i := 1; i < len(pairs); i += 2 {
		pairs[i] = g.value(b.elem, pairs[i])
	}
	return g.pack(pairs...)
}
