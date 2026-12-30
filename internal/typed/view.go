package typed

import (
	"fmt"
	"go/token"
	"go/types"
	"slices"

	fixed "github.com/loov/schedtest/internal/compiler"
	"golang.org/x/tools/go/ssa"
)

// A movable slice needs a snapshot of its start, length and capacity.
// The start is a cell number in the same address space as *T arguments.
// Always register the entire backing so two overlapping views agree on
// the number of every element.
type viewPlan struct {
	headers      map[*cell]*viewHeader
	publications []*publication
	values       map[ssa.Value]bool
	starts       map[*cell]int
}

var descriptorType = types.NewArray(types.Typ[types.Int], 3)

func (c *compiler) fixedView(v *cell) (string, bool) {
	if v == nil || !v.array || v.length != nil || v.backing == nil || !slices.Contains(c.shared, v.backing) {
		return "", false
	}
	a := v.backing
	t, ok := a.typ.Underlying().(*types.Array)
	if !ok || !scalar(t.Elem()) || len(a.members) > 64 || len(a.members) == 0 {
		return "", false
	}
	start, ok := c.views.starts[a]
	if !ok {
		c.refs.init()
		k := t.Elem().Underlying().(*types.Basic).Kind()
		start = len(c.refs.roots[k])
		for i := range a.members {
			c.refs.roots[k] = append(c.refs.roots[k], a.member(i))
		}
		c.views.starts[a] = start
	}
	return fmt.Sprintf("[3]int{%d,%d,%d}", start+v.offset, len(v.members), cap(v.members)), true
}

func (c *compiler) planViews() error {
	c.views = viewPlan{headers: map[*cell]*viewHeader{}, values: map[ssa.Value]bool{}, starts: map[*cell]int{}}
	for _, fn := range c.functions {
		for _, b := range fn.Blocks {
			for _, ins := range b.Instrs {
				x, ok := ins.(*ssa.Store)
				if !ok {
					continue
				}
				header := c.cells[x.Addr]
				if header == nil || header.target == nil || header.target.length != nil {
					continue
				}
				if _, slice := header.typ.Underlying().(*types.Slice); !slice {
					continue
				}
				init, ok := c.fixedView(header.target)
				if !ok {
					return at(fn, x.Pos(), "need a bounded scalar backing for a mutable slice")
				}
				field := &cell{typ: descriptorType, field: fmt.Sprintf("X%d", len(c.shared)), label: header.label, input: init}
				c.shared = append(c.shared, field)
				c.views.headers[header] = &viewHeader{cell: field, initialLen: len(header.target.members)}
				header.target = nil
			}
		}
	}
	return nil
}

func (c *compiler) bindView(v ssa.Value) bool {
	if c.views.values[v] {
		return true
	}
	t, ok := v.Type().Underlying().(*types.Slice)
	if !ok || !scalar(t.Elem()) || c.cells[v] != nil {
		return false
	}
	c.views.values[v] = true
	c.variable(v)
	return true
}

func (c *compiler) viewOperand(v ssa.Value) (string, bool) {
	if c.views.values[v] {
		return c.vars[v], true
	}
	return c.fixedView(c.cells[v])
}

func returnsView(fn *ssa.Function) bool {
	for r := range fn.Signature.Results().Variables() {
		if _, ok := r.Type().Underlying().(*types.Slice); ok {
			return true
		}
	}
	return false
}

func (c *compiler) viewResult(call *ssa.Call, fn *ssa.Function, index int) bool {
	t, ok := fn.Signature.Results().At(index).Type().Underlying().(*types.Slice)
	if !ok || !scalar(t.Elem()) || len(c.targets(call)) != 1 {
		return false
	}
	for _, result := range results(call) {
		if resultIndex(result) == index && !c.bindView(result) {
			return false
		}
	}
	return true
}

func (c *compiler) loadView(x *ssa.UnOp) bool {
	h := c.views.headers[c.cells[x.X]]
	if x.Op != token.MUL || h == nil {
		return false
	}
	if !c.observers[x.Parent()] {
		if h.publish != nil {
			return false
		}
		h.loaded = true
	}
	return c.bindView(x)
}

func (c *compiler) viewSize(x *ssa.Call) int {
	op, ok := x.Call.Value.(*ssa.Builtin)
	if !ok || len(x.Call.Args) != 1 || !c.views.values[x.Call.Args[0]] {
		return 0
	}
	switch op.Object() {
	case types.Universe.Lookup("len"):
		return 1
	case types.Universe.Lookup("cap"):
		return 2
	}
	return 0
}

func (c *compiler) viewIndex(x *ssa.IndexAddr) bool {
	if !c.views.values[x.X] {
		return false
	}
	if c.observers[x.Parent()] {
		load, ok := x.X.(*ssa.UnOp)
		if !ok {
			return false
		}
		h := c.views.headers[c.cells[load.X]]
		i := nonnegative(x.Index, -1)
		if h == nil || i < 0 || i >= h.initialLen {
			return false
		}
		h.required = max(h.required, i+1)
	} else {
		c.prints = true
	}
	return c.bindReference(x)
}

func (c *compiler) reslice(x *ssa.Slice) bool {
	if !c.views.values[x.X] || c.observers[x.Parent()] || x.High != nil || x.Max != nil || nonnegative(x.Low, 0) < 0 {
		return false
	}
	c.prints = true
	return c.bindView(x)
}

func (c *compiler) viewFault(ins ssa.Instruction, format string, args string) {
	c.textPayload = true
	pkg := c.world + "Fmt"
	if c.linked {
		pkg = fixed.Fragment("@fmt")
	}
	prefix := fixed.AssertionPrefix(ins.Parent(), ins.Pos()) + "runtime error: "
	c.saveFault(fault{printed: true, panicType: "runtime.boundsError"}, func() {
		c.line("s.text=%q+%s.Sprintf(%q,%s)", prefix, pkg, format, args)
	})
}

func (c *compiler) emitViewIndex(x *ssa.IndexAddr) {
	base := c.vars[x.X]
	if c.observers[x.Parent()] {
		c.line("%s=%s[0]+%d", c.vars[x], base, nonnegative(x.Index, -1))
		return
	}
	c.line("{")
	i := c.operand(x.Index, "index")
	c.line("if uint64(%s)>=uint64(%s[1]){", i, base)
	if x.Index.Type().Underlying().(*types.Basic).Info()&types.IsUnsigned == 0 {
		c.line("if %s<0{", i)
		c.viewFault(x, "index out of range [%d]", i)
		c.line("}")
	}
	c.viewFault(x, "index out of range [%d] with length %d", i+","+base+"[1]")
	c.line("}")
	c.line("%s=%s[0]+int(%s)}", c.vars[x], base, i)
}

func (c *compiler) emitReslice(x *ssa.Slice) {
	base := c.vars[x.X]
	lo := nonnegative(x.Low, 0)
	c.line("if %d>%s[1]{", lo, base)
	c.viewFault(x, "slice bounds out of range [%d:%d]", fmt.Sprintf("%d,%s[1]", lo, base))
	c.line("}")
	c.line("%s=[3]int{%s[0]+%d,%s[1]-%d,%s[2]-%d}", c.vars[x], base, lo, base, lo, base, lo)
}
