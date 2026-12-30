package compiler

import (
	"go/token"
	"go/types"
	"slices"

	"golang.org/x/tools/go/ssa"
)

// setupView describes a constant view into a shared world field. The
// elements remain mutable even if the descriptor never changes.
type setupView struct {
	field, low, high, limit int
	element                 bool
	array                   bool
}

// An element can be reached through slices with different bounds.
// Only its backing field and absolute offset identify the cell.
type scalarCell struct{ field, offset int }

func (e *emitter) initialize(dst setupView, c ssa.Value) {
	key := scalarCell{dst.field, dst.low}
	if i, ok := e.initialIndex[key]; ok {
		e.initialValues[i].value = c
		return
	}
	e.initialIndex[key] = len(e.initialValues)
	e.initialValues = append(e.initialValues, initialValue{dst, c})
}

func (e *emitter) initial(key scalarCell, t types.Type) ssa.Value {
	if i, ok := e.initialIndex[key]; ok {
		return e.initialValues[i].value
	}
	return ssa.NewConst(nil, t)
}

type initialValue struct {
	dst   setupView
	value ssa.Value
}

type setupViews struct {
	values map[ssa.Value]setupView
	cells  map[ssa.Value]*viewCell
}

func (e *emitter) viewInstruction(v *setupViews, ins ssa.Instruction) {
	bound := func(x ssa.Value, fallback int) int {
		if x == nil {
			return fallback
		}
		n, ok := staticIndex(x)
		if !ok {
			fail(e.root, ins, "dynamic setup index")
		}
		return n
	}
	source := func(x ssa.Value) setupView {
		if id, ok := e.fields[x]; ok {
			if a, ok := e.types[id].(*types.Array); ok {
				return setupView{field: id, high: int(a.Len()), limit: int(a.Len())}
			}
		}
		if r, ok := v.values[x]; ok && !r.element {
			return r
		}
		fail(e.root, ins, "unknown setup array")
		return setupView{}
	}
	switch x := ins.(type) {
	case *ssa.IndexAddr:
		r := source(x.X)
		i := bound(x.Index, 0)
		if i >= r.high-r.low {
			fail(e.root, x, "setup index out of bounds")
		}
		r.low += i
		r.element, r.array = true, false
		v.values[x] = r
	case *ssa.Slice:
		r := source(x.X)
		low := bound(x.Low, 0)
		high := bound(x.High, r.high-r.low)
		limit := bound(x.Max, r.limit-r.low)
		if low > high || high > limit || limit > r.limit-r.low {
			fail(e.root, x, "setup slice out of bounds")
		}
		v.values[x] = setupView{field: r.field, low: r.low + low, high: r.low + high, limit: r.low + limit}
	case *ssa.Store:
		if c, ok := x.Val.(*ssa.Const); ok && scalar(c.Type()) {
			dst, ok := v.values[x.Addr]
			if id, field := e.fields[x.Addr]; field && scalar(e.types[id]) {
				dst = setupView{field: id}
			} else if !ok || !dst.element {
				fail(e.root, x, "unknown scalar initializer destination")
			}
			e.initialize(dst, c)
			return
		}
		r, known := v.values[x.Val]
		if dst, ok := v.values[x.Addr]; ok && dst.element {
			if id, shared := e.fields[x.Val]; shared && scalar(e.types[id]) {
				r, known = setupView{field: id, element: true}, true
			}
			if !known || !r.element {
				fail(e.root, x, "expected a setup element address")
			}
			e.initialEdges = append(e.initialEdges, initialEdge{dst, r})
			return
		}
		if id, ok := e.fields[x.Val]; ok {
			if a, array := e.types[id].(*types.Array); array && scalar(a.Elem()) {
				r = source(x.Val)
				r.array, known = true, true
			}
		}
		a, cell := x.Addr.(*ssa.Alloc)
		_, set := v.cells[x.Addr]
		if !cell || !known || set {
			fail(e.root, x, "expected one setup view initializer")
		}
		v.cells[x.Addr] = &viewCell{setupView: r, id: -1, heap: a.Heap}
	case *ssa.UnOp:
		r, ok := v.cells[x.X]
		if !ok || x.Op != token.MUL {
			fail(e.root, x, "unsupported setup load")
		}
		v.values[x] = r.setupView
	default:
		panic("unexpected setup view instruction")
	}
}

func (r setupView) load(e *emitter, name string) {
	if r.array {
		e.line("%s=&s.W%d", name, r.field)
	} else if r.element {
		e.line("%s=&s.W%d[%d]", name, r.field, r.low)
	} else {
		e.line("%s=s.W%d[%d:%d:%d]", name, r.field, r.low, r.high, r.limit)
	}
	e.line("a%s=@addrSSA{base:%d,off:%d}", name, r.field, r.low)
}

// A captured variable has one cell even if several closures reference
// it. Assigning a view to another variable copies the descriptor and
// gives the new variable a distinct cell.
type viewCell struct {
	setupView
	heap    bool // the captured descriptor itself has a memory gate
	id      int  // world field, or -1 for an immutable descriptor
	targets origins
}

func (r setupView) initial() origins {
	return origins{slots: []int{r.field}, bound: r.limit - r.low, length: r.high - r.low}
}

func (h *viewCell) init(e *emitter) {
	if h.element {
		e.line("m.Initial.W%d=@addrSSA{%d,%d}", h.id, h.field, h.low)
	} else {
		e.line("m.Initial.W%d=@sliceSSA{@addrSSA{%d,%d},%d,%d}", h.id, h.field, h.low, h.high-h.low, h.limit-h.low)
	}
}

func (r *origins) include(other origins) bool {
	before, bound, length := len(r.slots), r.bound, r.length
	for _, id := range other.slots {
		if !slices.Contains(r.slots, id) {
			r.slots = append(r.slots, id)
		}
	}
	r.bound = max(r.bound, other.bound)
	r.length = max(r.length, other.length)
	return len(r.slots) != before || r.bound != bound || r.length != length
}

func (e *emitter) collectViews() {
	for _, b := range e.groups {
		for _, ins := range b.code {
			x, ok := ins.(*ssa.Store)
			if !ok {
				continue
			}
			h := b.views[x.Addr]
			if h == nil {
				continue
			}
			if h.array {
				fail(b.fn, x, "reassigned setup array pointer")
			}
			if h.id < 0 {
				h.id = len(e.types)
				h.targets = h.initial()
				e.types = append(e.types, x.Val.Type())
				e.headers = append(e.headers, h)
			}
			b.stores = append(b.stores, x)
		}
	}
}

// planViews follows stores across scheduling points and actor instances.
// Each pass includes one more store in the chain leading to a load.
// Acyclic actors execute each store at most once.
func (e *emitter) planViews() {
	stores := 0
	for _, b := range e.groups {
		stores += len(b.stores) * (b.end - b.first)
	}
	e.published = make(map[ssa.Value]*backing)
	e.publishedJoins = make(map[ssa.Value]bool)
	for _, b := range e.groups {
		e.planEdges(b)
	}
	if stores == 0 && len(e.sites) == 0 {
		return
	}
	for _, b := range e.groups {
		for _, x := range b.stores {
			e.publish(b, x.Val)
		}
	}
	e.sizing = true
	for range max(1, stores) {
		changed := false
		for _, b := range e.groups {
			l := e.layout(b)
			for _, x := range b.stores {
				r, ok := l.refs[x.Val]
				if !ok {
					fail(b.fn, x, "unknown captured view source")
				}
				for _, id := range r.slots {
					if id >= l.shared {
						fail(b.fn, x, "private backing escapes to shared view")
					}
				}
				if b.views[x.Addr].targets.include(r) {
					changed = true
				}
			}
		}
		if !changed {
			break
		}
	}

	e.sizing = false
	for _, slot := range e.sites {
		e.types[slot.id] = types.NewArray(slot.elem, int64(slot.stride()*len(e.labels)))
	}
}
