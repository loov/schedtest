package ssac

import (
	"go/types"

	"golang.org/x/tools/go/ssa"
)

// A setup struct has a stable address. Resolve field paths to world
// slots once so every use shares the slot's journal and access mask.
type record struct {
	fields    []*record
	slot, end int // contiguous world slots [slot,end)
}

func (e *emitter) record(at *ssa.Alloc, t types.Type) *record {
	if len(e.types) >= 1024 {
		fail(e.root, at, "too many shared fields")
	}
	if isMutex(t) {
		e.mutexes[len(e.types)] = true
	} else if st, ok := t.Underlying().(*types.Struct); ok {
		if n, ok := types.Unalias(t).(*types.Named); ok {
			if n.Obj().Pkg() != e.root.Pkg.Pkg || e.allowStruct == nil || !e.allowStruct(n) {
				fail(e.root, at, "external or contract-bearing struct "+t.String())
			}
		}
		if st.NumFields() == 0 {
			fail(e.root, at, "empty shared struct")
		}
		r := &record{slot: len(e.types)}
		for field := range st.Fields() {
			r.fields = append(r.fields, e.record(at, field.Type()))
		}
		r.end = len(e.types)
		return r
	} else if a, ok := t.(*types.Array); !scalar(t) && (!ok || a.Len() == 0 || a.Len() > 1<<16 || !scalar(a.Elem())) {
		fail(e.root, at, "unsupported shared field "+t.String())
	}
	id := len(e.types)
	e.types = append(e.types, t)
	return &record{slot: id, end: id + 1}
}

type records map[ssa.Value]*record

func (r records) bind(x *ssa.FieldAddr, slots map[ssa.Value]int) bool {
	parent := r[x.X]
	if parent == nil {
		return false
	}
	field := parent.fields[x.Field]
	if field.fields != nil {
		r[x] = field
	} else {
		slots[x] = field.slot
	}
	return true
}

// SSA often builds a composite literal in a temporary and then copies
// it into the captured allocation. Freeze its fields at the load, since
// later stores can overwrite the source before the assignment.
func (e *emitter) loadRecord(x *ssa.UnOp, r *record) []*ssa.Const {
	fields := make([]*ssa.Const, r.end-r.slot)
	for i, t := range e.types[r.slot:r.end] {
		if !scalar(t) {
			fail(e.root, x, "need scalar fields for setup struct copy")
		}
		fields[i] = ssa.NewConst(nil, t)
	}
	for _, init := range e.initialValues {
		if id := init.dst.field; id >= r.slot && id < r.end {
			fields[id-r.slot] = init.value
		}
	}
	return fields
}
