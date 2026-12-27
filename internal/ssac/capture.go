package ssac

import (
	"go/token"
	"go/types"

	"golang.org/x/tools/go/ssa"
)

// setupView describes a constant view into a shared world field. The
// elements remain mutable. Replacing the descriptor itself would need
// another shared field and a different set of possible backings.
type setupView struct {
	field, low, high, limit int
	element                 bool
}

type setupViews struct {
	values map[ssa.Value]setupView
	cells  map[ssa.Value]setupView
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
		r.element = true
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
		r, known := v.values[x.Val]
		_, cell := x.Addr.(*ssa.Alloc)
		_, set := v.cells[x.Addr]
		if !cell || !known || set {
			fail(e.root, x, "expected one setup view initializer")
		}
		v.cells[x.Addr] = r
	case *ssa.UnOp:
		r, ok := v.cells[x.X]
		if !ok || x.Op != token.MUL {
			fail(e.root, x, "unsupported setup load")
		}
		v.values[x] = r
	default:
		panic("unexpected setup view instruction")
	}
}

func (r setupView) load(e *emitter, name string) {
	if r.element {
		e.line("%s=&s.W%d[%d]", name, r.field, r.low)
	} else {
		e.line("%s=s.W%d[%d:%d:%d]", name, r.field, r.low, r.high, r.limit)
	}
	e.line("a%s=addrSSA{base:%d,off:%d}", name, r.field, r.low)
}
