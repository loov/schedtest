package ssac

import (
	"go/types"

	"golang.org/x/tools/go/ssa"
)

// A setup struct has a stable address. Resolve field paths to world
// slots once so every use shares the slot's journal and access mask.
type record struct {
	fields []*record
	slot   int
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
		r := &record{}
		for field := range st.Fields() {
			r.fields = append(r.fields, e.record(at, field.Type()))
		}
		return r
	} else if a, ok := t.(*types.Array); !scalar(t) && (!ok || a.Len() == 0 || a.Len() > 1<<16 || !scalar(a.Elem())) {
		fail(e.root, at, "unsupported shared field "+t.String())
	}
	id := len(e.types)
	e.types = append(e.types, t)
	return &record{slot: id}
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

func (b *body) bindFields() {
	for _, ins := range b.code {
		switch x := ins.(type) {
		case *ssa.DebugRef:
			continue
		case *ssa.FieldAddr:
			if b.records.bind(x, b.captures) {
				b.omit[x] = true
				continue
			}
		}
		for _, operand := range ins.Operands(nil) {
			if b.records[*operand] != nil {
				fail(b.fn, ins, "unsupported use of shared struct")
			}
		}
	}
}
