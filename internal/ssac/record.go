package ssac

import (
	"go/types"

	"golang.org/x/tools/go/ssa"
)

// Setup structs and nested arrays have stable addresses. Resolve field
// and row paths once so every use shares a journal and access mask.
type record struct {
	fields    []*record
	slot, end int // contiguous world slots [slot,end)
}

const maxSharedFields = 1024

// Each statically addressed row has its own field bindings. A row
// must occupy at least one slot so the same limit bounds nested arrays.
func recordArray(a *types.Array) bool {
	_, ok := a.Elem().Underlying().(*types.Struct)
	return ok && a.Len() > 0 && a.Len() <= maxSharedFields
}

func (e *emitter) record(at ssa.Instruction, t types.Type) *record {
	if len(e.types) >= maxSharedFields {
		fail(e.root, at, "too many shared fields")
	}
	if at == nil && opaqueCaseField(t) {
		// No world slot. The constructor checks this field for zero,
		// and bind rejects an attempt to address it.
		return &record{slot: len(e.types), end: len(e.types)}
	}
	if named, ok := types.Unalias(t).(*types.Named); ok && registerScalar(t) {
		if named.Obj().Pkg() != e.root.Pkg.Pkg || e.allowStruct == nil || !e.allowStruct(named) {
			fail(e.root, at, "external or contract-bearing integer "+t.String())
		}
		t = t.Underlying()
	}
	word := isWaitGroup(t) || isOnce(t) || atomicScalar(t) != nil
	if isMutex(t) || isRWMutex(t) {
		e.mutexes[len(e.types)] = true
	} else if at != nil && syncType(t, "Cond") {
		id := len(e.types)
		e.conditions[id] = &condition{field: id, mutex: -1, site: at}
	} else if st, ok := t.Underlying().(*types.Struct); ok && !word {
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
	} else if !word && !scalar(t) {
		a, ok := types.Unalias(t).(*types.Array)
		if !ok || !scalarArray(a) && !recordArray(a) {
			fail(e.root, at, "unsupported shared field "+t.String())
		}
		if !scalar(a.Elem()) {
			r := &record{slot: len(e.types)}
			for range a.Len() {
				row := e.record(at, a.Elem())
				if row.end == row.slot {
					fail(e.root, at, "empty shared array row")
				}
				r.fields = append(r.fields, row)
			}
			r.end = len(e.types)
			return r
		}
		t = a
	}
	id := len(e.types)
	e.types = append(e.types, t)
	return &record{slot: id, end: id + 1}
}

// Charge the array limit across all dimensions before allocating any
// row slots. Each innermost array keeps its ordinary scalar backing.
func scalarArray(a *types.Array) bool {
	limit := int64(1 << 16)
	for {
		if a.Len() == 0 || a.Len() > limit {
			return false
		}
		if scalar(a.Elem()) {
			return true
		}
		limit /= a.Len()
		row, ok := a.Elem().(*types.Array)
		if !ok {
			return false
		}
		a = row
	}
}

type records map[ssa.Value]*record

func (r records) bind(x *ssa.FieldAddr, slots map[ssa.Value]int) bool {
	parent := r[x.X]
	if parent == nil {
		return false
	}
	field := parent.fields[x.Field]
	if field.fields == nil && field.slot == field.end {
		fail(x.Parent(), x, "cannot access an opaque case field")
	}
	r.bindChild(x, field, slots)
	return true
}

func (r records) bindRow(x *ssa.IndexAddr, slots map[ssa.Value]int) bool {
	parent := r[x.X]
	if parent == nil {
		return false
	}
	i, ok := staticIndex(x.Index)
	if !ok || i >= len(parent.fields) {
		fail(x.Parent(), x, "need a constant row index in bounds")
	}
	r.bindChild(x, parent.fields[i], slots)
	return true
}

// A record address is the slot of its first field. Only a field
// selection can consume that address. The selected scalar has its own
// ordinary address which can survive a gate or alias a fixed field.
func (b *body) recordRow(v ssa.Value) *record {
	x, ok := v.(*ssa.IndexAddr)
	if !ok {
		return nil
	}
	if _, ok := x.Type().(*types.Pointer).Elem().Underlying().(*types.Struct); !ok {
		return nil
	}
	return b.records[x.X]
}

func (l *layout) bindRecordRow(b *body, x *ssa.IndexAddr, rows *record) {
	if b.end == 0 {
		fail(b.fn, x, "need an actor to select a record row")
	}
	st := x.Type().(*types.Pointer).Elem().Underlying().(*types.Struct)
	for f := range st.Fields() {
		if !registerScalar(f.Type()) {
			fail(b.fn, x, "need scalar fields in a selected record")
		}
	}
	for i, row := range rows.fields {
		if len(row.fields) != st.NumFields() || row.end-row.slot != st.NumFields() || row.slot != rows.slot+i*st.NumFields() {
			fail(b.fn, x, "need one fixed slot per record field")
		}
	}
	if l.recordRows == nil {
		l.recordRows = records{}
	}
	l.recordRows[x] = rows
}

func (l *layout) checkRecordRows(b *body) {
	if len(l.recordRows) == 0 {
		return
	}
	for _, ins := range b.code {
		if b.omit[ins] {
			continue
		}
		for _, operand := range ins.Operands(nil) {
			if l.recordRows[*operand] == nil {
				continue
			}
			if sel, ok := ins.(*ssa.FieldAddr); !ok || sel.X != *operand {
				fail(b.fn, ins, "selected record can only be used to address a field")
			}
		}
	}
}

// Each innermost row occupies one consecutive world slot. Restrict
// the address and dependency masks to the rows reachable by this actor
// group. Actor.Index gives a global ID, including any earlier groups.
func (l *layout) bindRows(b *body, x *ssa.IndexAddr, rows *record) {
	if b.recordRow(x) != nil {
		l.bindRecordRow(b, x, rows)
		return
	}
	row, ok := x.Type().(*types.Pointer).Elem().(*types.Array)
	if !ok || !scalar(row.Elem()) || b.end == 0 {
		fail(b.fn, x, "need an innermost array row in an actor")
	}
	var first, end int
	if b.index[x.Index] {
		first, end = b.first, b.end
	} else if c, ok := x.Index.(*ssa.Call); ok {
		end = b.choiceBound(c)
	}
	if end <= first || end > len(rows.fields) {
		// The actor's bounds check precedes address formation. For an
		// index computed at run time, account for every possible row.
		first, end = 0, len(rows.fields)
	}
	r := origins{bound: int(row.Len()), length: int(row.Len())}
	for _, field := range rows.fields[first:end] {
		r.slots = append(r.slots, field.slot)
	}
	if l.rows == nil {
		l.rows = records{}
	}
	l.rows[x] = rows
	l.refs[x] = r
}

func (r records) bindChild(x ssa.Value, field *record, slots map[ssa.Value]int) {
	if field.fields != nil {
		r[x] = field
	} else {
		slots[x] = field.slot
	}
}

// SSA often builds a composite literal in a temporary and then copies
// it into the captured allocation. Freeze its fields at the load, since
// later stores can overwrite the source before the assignment.
func (e *emitter) loadRecord(x *ssa.UnOp, r *record) []ssa.Value {
	fields := make([]ssa.Value, r.end-r.slot)
	for i, t := range e.types[r.slot:r.end] {
		if !scalar(t) {
			fail(e.root, x, "need scalar fields for setup struct copy")
		}
		fields[i] = e.initial(scalarCell{field: r.slot + i}, t)
	}
	return fields
}
