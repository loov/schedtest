package typed

import (
	"fmt"
	"go/token"
	"go/types"
	"runtime"
	"slices"

	codegen "github.com/loov/schedtest/internal/compiler"
	modelruntime "github.com/loov/schedtest/internal/runtime"
	"golang.org/x/tools/go/ssa"
)

// A movable slice needs a snapshot of its start, length and capacity.
// The start is a cell number in the same address space as *T arguments.
// Always register the entire backing so two overlapping views agree on
// the number of every element.
type viewPlan struct {
	pool         *backingPool
	captures     map[*ssa.Store]*cell
	headers      map[*cell]*viewHeader
	publications []*publication
	values       map[ssa.Value]bool
	starts       map[*cell]int
	growth       map[*ssa.Call]*cell
}

var descriptorType = types.NewArray(types.Typ[types.Int], 3)

func (c *compiler) fixedView(v *cell) (string, bool) {
	if v == nil || !v.array || v.length != nil || v.backing == nil || !slices.Contains(c.shared, v.backing) {
		return "", false
	}
	return c.arrayDescriptor(v)
}

func (c *compiler) arrayDescriptor(v *cell) (string, bool) {
	a := v.backing
	if p := c.views.pool; p != nil && p.local == a {
		return "", false
	}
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
				if _, ptr := header.typ.Underlying().(*types.Pointer); ptr {
					c.sharedPointer(header)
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
				c.views.headers[header] = &viewHeader{cell: field, initialLen: len(header.target.members), capacityLimit: c.growing[header]}
				if c.ownsPointerSlice(header) {
					c.views.headers[header].bound = header.target
				}
				header.target = nil
			}
		}
	}
	// Registration order must not decide whether a writer can lend
	// storage just to checks or has to keep it for another actor.
	if len(c.views.headers) > 0 {
		for _, fn := range c.functions {
			for _, free := range fn.FreeVars {
				if h := c.views.headers[c.cells[free]]; h != nil {
					for _, use := range *free.Referrers() {
						if _, ok := use.(*ssa.UnOp); ok {
							h.loaded = true
						}
					}
				}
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
	if !ok || !scalar(t.Elem()) && c.nodes.element(t.Elem()) == nil || c.cells[v] != nil {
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
	if h.bound != nil {
		if c.observers[x.Parent()] {
			return false
		}
		c.cells[x] = h.bound
		c.omit[x] = true
		return true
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
	if !c.bindReference(x) {
		return false
	}
	if k := c.nodes.element(x.Type().(*types.Pointer).Elem()); k != nil {
		c.nodes.links[x] = k
		c.cells[x].typ = types.Typ[types.Int]
	}
	return true
}

// A descriptor containing actor-local addresses must stay with this
// actor. Passing it to a helper or writing it into a captured header
// would require proving the lifetime of every derived view.
func (c *compiler) actorView(v ssa.Value) bool {
	for _, use := range *v.Referrers() {
		switch x := use.(type) {
		case *ssa.DebugRef:
		case *ssa.IndexAddr:
			for _, ref := range *x.Referrers() {
				switch op := ref.(type) {
				case *ssa.DebugRef, *ssa.UnOp, *ssa.BinOp:
				case *ssa.Store:
					if op.Addr != x {
						return false
					}
				default:
					return false
				}
			}
		case *ssa.Phi:
			if !singleVisit(x.Block()) || !c.actorView(x) {
				return false
			}
		case *ssa.Slice:
			if !c.actorView(x) {
				return false
			}
		case *ssa.Call:
			op, ok := x.Call.Value.(*ssa.Builtin)
			if !ok || (op.Object() != types.Universe.Lookup("len") && op.Object() != types.Universe.Lookup("cap") && c.appends[x] == nil) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// A phi copies the descriptor of the edge taken. Both the original
// view and the result of an append can remain live independently.
func (c *compiler) viewJoin(p *ssa.Phi) bool {
	t, ok := p.Type().Underlying().(*types.Slice)
	if !ok || !scalar(t.Elem()) || !c.actors[p.Parent()] || !singleVisit(p.Block()) {
		return false
	}
	local := c.actorView(p)
	for _, edge := range p.Edges {
		if !local {
			if _, ok := c.fixedView(c.cells[edge]); !ok {
				return false
			}
			continue
		}
		if _, ok := c.actorDescriptor(edge); !ok {
			return false
		}
	}
	return c.bindView(p)
}

func (c *compiler) actorDescriptor(src ssa.Value) (string, bool) {
	v := c.cells[src]
	if v != nil && v.local && v.array && v.indexValue == nil && v.backing != nil && !v.backing.private && v.length == nil {
		return c.arrayDescriptor(v)
	}
	return c.viewOperand(src)
}

func (c *compiler) sliceSource(x *ssa.Slice) (string, bool) {
	if p := c.views.pool; p != nil && p.dynamic == x {
		n := len(p.local.members)
		return fmt.Sprintf("[3]int{%s,%d,%d}", c.vars[p.alloc], n, n), true
	}
	if v := c.cells[x.X]; v != nil && v.local && c.actors[x.Parent()] && c.actorView(x) {
		return c.actorDescriptor(x.X)
	}
	return c.viewOperand(x.X)
}

func (c *compiler) reslice(x *ssa.Slice) bool {
	if c.observers[x.Parent()] {
		return false
	}
	if _, ok := c.sliceSource(x); !ok && !(codegen.IsMakeSlice(x) && c.publishMake(x)) {
		return false
	}
	if (x.Low != nil || x.High != nil) && !codegen.IsMakeSlice(x) {
		c.prints = true
	}
	return c.bindView(x)
}

func (c *compiler) viewFault(ins ssa.Instruction, format string, args string) {
	c.textPayload = true
	pkg := c.world + "Fmt"
	if c.linked {
		pkg = codegen.Fragment("@fmt")
	}
	prefix := codegen.AssertionPrefix(ins.Parent(), ins.Pos()) + "runtime error: "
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

// A slice checks bounds from right to left, before narrowing any
// unsigned index to the machine word used by the descriptor.
func (c *compiler) emitReslice(x *ssa.Slice) {
	base, _ := c.sliceSource(x)
	if codegen.IsMakeSlice(x) {
		elem := x.Type().Underlying().(*types.Slice).Elem()
		size := types.SizesFor("gc", runtime.GOARCH).Sizeof(elem)
		c.line("{view:=%s", base)
		n := c.operand(x.High, "length")
		c.runtimeError(x, fmt.Sprintf("uint64(%s)>%d", n, modelruntime.MaxElements(size, 0)), "makeslice: len out of range")
		c.runtimeError(x, fmt.Sprintf("uint64(%s)>uint64(view[2])", n), "makeslice: cap out of range")
		c.line("view[1]=int(%s);%s=view}", n, c.vars[x])
		return
	}
	c.line("{base:=%s", base)
	bound := func(v ssa.Value, name, fallback string) string {
		if v == nil {
			return fallback
		}
		return c.operand(v, name)
	}
	lo := bound(x.Low, "low", "0")
	hi := bound(x.High, "high", "base[1]")
	end := bound(x.Max, "most", "base[2]")
	limit := "capacity"
	if _, array := x.X.Type().Underlying().(*types.Pointer); array {
		limit = "length"
	}
	check := func(v ssa.Value, index, max, negative, overflow string) {
		if v == nil {
			return
		}
		if v.Type().Underlying().(*types.Basic).Info()&types.IsUnsigned == 0 {
			c.line("if %s<0{", index)
			c.viewFault(x, "slice bounds out of range "+negative, index)
			c.line("}")
		}
		c.line("if uint64(%s)>uint64(%s){", index, max)
		c.viewFault(x, "slice bounds out of range "+overflow, index+","+max)
		c.line("}")
	}
	if x.Max != nil {
		check(x.Max, end, "base[2]", "[::%d]", "[::%d] with "+limit+" %d")
		check(x.High, hi, end, "[:%d:]", "[:%d:%d]")
		check(x.Low, lo, hi, "[%d::]", "[%d:%d:]")
	} else {
		check(x.High, hi, end, "[:%d]", "[:%d] with "+limit+" %d")
		check(x.Low, lo, hi, "[%d:]", "[%d:%d]")
	}
	c.line("%s=[3]int{base[0]+int(%s),int(%s)-int(%s),int(%s)-int(%s)}}", c.vars[x], lo, hi, lo, end, lo)
}

// A fixed view can borrow a Go slice during the call. Go's copy
// handles both overlap directions without a temporary snapshot.
func sliceCopy(x *ssa.Call) bool {
	b, ok := x.Call.Value.(*ssa.Builtin)
	return ok && b.Object() == types.Universe.Lookup("copy")
}

func (c *compiler) planCopy(x *ssa.Call) bool {
	if c.observers[x.Parent()] || len(x.Call.Args) != 2 {
		return false
	}
	for _, arg := range x.Call.Args {
		v := c.cells[arg]
		if v == nil || !v.array || v.length != nil || v.indexValue != nil || v.backing == nil || v.backing.selection != "" || len(v.backing.members) > 64 {
			return false
		}
		slice, ok := arg.Type().Underlying().(*types.Slice)
		if !ok || !scalar(slice.Elem()) && c.nodes.roots[v.backing] == nil {
			return false
		}
	}
	c.variable(x)
	return true
}

func (c *compiler) emitCopy(x *ssa.Call) {
	view := func(v *cell) string {
		return fmt.Sprintf("%s[%d:%d]", v.backing.reference(), v.offset, v.offset+len(v.members))
	}
	c.line("%s=copy(%s,%s)", c.vars[x], view(c.cells[x.Call.Args[0]]), view(c.cells[x.Call.Args[1]]))
	if c.memory && len(c.gaps) > 0 {
		c.line("acted=true")
	}
}

// An acyclic make in a single actor can use one shared array per site.
// Bind all inputs of a published join before scanning the blocks. A
// predecessor may appear later in the function's block list.
func (c *compiler) bindPublishedJoins(fn *ssa.Function) error {
	if len(c.entries) != 1 || fn != c.entries[0].fn || len(c.views.headers) == 0 {
		return nil
	}
	for _, b := range fn.Blocks {
		for _, ins := range c.code(b) {
			x, ok := ins.(*ssa.Store)
			if !ok || c.views.headers[c.cells[x.Addr]] == nil {
				continue
			}
			join, ok := x.Val.(*ssa.Phi)
			if !ok || !singleVisit(join.Block()) {
				continue
			}
			for _, edge := range join.Edges {
				view, ok := edge.(*ssa.Slice)
				if !ok || !codegen.IsMakeSlice(view) || c.cells[view] != nil {
					continue
				}
				a := view.X.(*ssa.Alloc)
				t := a.Type().(*types.Pointer).Elem().(*types.Array)
				if singleUser(a) != view || !singleVisit(a.Block()) || !scalar(t.Elem()) || t.Len() > 64 || nonnegative(view.High, -1) < 0 {
					continue
				}
				v := c.sharedArray(t, a.Comment)
				if v == nil {
					return at(fn, a.Pos(), "need a bounded array for a published slice")
				}
				c.cells[a] = v
				c.omit[a] = true
				if !c.view(view) {
					return at(fn, view.Pos(), "need a fixed view of a published array")
				}
			}
		}
	}
	return nil
}
