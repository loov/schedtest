package compiler

import (
	"go/constant"
	"go/token"
	"go/types"
	"math/bits"

	"golang.org/x/tools/go/ssa"
)

func scalarLocal(v ssa.Value) bool {
	a, ok := v.(*ssa.Alloc)
	return ok && scalar(a.Type().(*types.Pointer).Elem())
}

// A callback parameter can be forwarded through other helpers. Keep
// the original target so each call sees the same captured cells. The
// ordinary call checks still apply when the callback actually runs.
func (p *expansion) callback(v ssa.Value) bool {
	if p.closures[v] != nil || p.targets[v] != nil {
		return true
	}
	fn, ok := v.(*ssa.Function)
	return ok && fn.Pkg == p.e.root.Pkg && len(fn.FreeVars) == 0
}

// SSA spills captured variables into cells. Keep the original callback,
// slice or element pointer when even nested closures only read the cell.
// A write through the pointer still updates the backing array.
type captureCell struct {
	ssa.Value
	init   *ssa.Store
	target ssa.Value
}

func cellInit(x *ssa.Alloc) *ssa.Store {
	if x.Block() != x.Parent().Blocks[0] {
		return nil
	}
	var init *ssa.Store
	captured := false
	for _, use := range *x.Referrers() {
		if _, ok := use.(*ssa.MakeClosure); ok {
			captured = true
		}
		if store, ok := use.(*ssa.Store); ok && store.Addr == x {
			if init != nil || store.Block() != x.Block() {
				return nil
			}
			init = store
		}
	}
	if !captured || init == nil || !onlyReadsCell(x, init) {
		return nil
	}
	return init
}

// A captured pointer to a row can be set after allocation. Keep
// its evaluated address, including the index chosen at that store.
// Refuse a read or a closure that could see the cell before the store.
func (p *expansion) capturedRow(x *ssa.Alloc) *captureCell {
	if p.end == 0 || p.e.lanes != nil {
		return nil
	}
	init := cellInit(x)
	if init == nil {
		return nil
	}
	row, ok := init.Val.(*ssa.IndexAddr)
	if !ok {
		return nil
	}
	if _, ok := row.Type().(*types.Pointer).Elem().Underlying().(*types.Struct); !ok {
		return nil
	}
	for _, ins := range x.Block().Instrs {
		if ins == init {
			return &captureCell{Value: x, init: init}
		}
		if _, debug := ins.(*ssa.DebugRef); debug {
			continue
		}
		for _, arg := range ins.Operands(nil) {
			if *arg == x {
				return nil
			}
		}
	}
	return nil
}

func (p *expansion) capturedParam(x *ssa.Alloc, args map[ssa.Value]ssa.Value) *captureCell {
	init := cellInit(x)
	if init == nil {
		return nil
	}
	param, ok := init.Val.(*ssa.Parameter)
	if !ok {
		return nil
	}
	target := args[param]
	element := p.end != 0 && p.e.lanes == nil && p.elementOperand(target)
	_, channel := param.Type().(*types.Chan)
	record := p.end != 0 && p.e.lanes == nil && p.records[target] != nil
	if !record && !element && !p.callback(target) && !p.actors[target] && !(channel && p.end != 0) {
		return nil
	}
	return &captureCell{Value: x, init: init, target: target}
}

// The actor itself can read the captured variable as well. Keep the
// initializer as a register so those reads and every callback see the
// same backing, even if a different slice later grows by append.
func (p *expansion) bindLocalView(x *ssa.Alloc) bool {
	if p.depth != 0 || p.end == 0 || p.e.lanes != nil {
		return false
	}
	t := x.Type().(*types.Pointer).Elem()
	view, slice := t.(*types.Slice)
	if !elementPointer(t) && !(slice && scalar(view.Elem())) {
		return false
	}
	init := cellInit(x)
	if init == nil {
		return false
	}
	if p.localViews == nil {
		p.localViews = make(map[ssa.Value]*captureCell)
	}
	p.localViews[x] = &captureCell{Value: x, init: init, target: init.Val}
	p.elementArgs = true
	return true
}

func onlyReadsCell(v ssa.Value, init *ssa.Store) bool {
	for _, use := range *v.Referrers() {
		if use == init {
			continue
		}
		switch u := use.(type) {
		case *ssa.DebugRef:
			continue
		case *ssa.UnOp:
			if u.Op != token.MUL {
				return false
			}
		case *ssa.MakeClosure:
			fn := u.Fn.(*ssa.Function)
			for i, binding := range u.Bindings {
				if binding == v && !onlyReadsCell(fn.FreeVars[i], nil) {
					return false
				}
			}
		default:
			return false
		}
		if init != nil && !before(init, use) {
			return false
		}
	}
	return true
}

// Only direct calls may consume a known closure. Bind cells, not
// their current contents, so later stores are visible to every call.
func (p *expansion) closure(x *ssa.MakeClosure) {
	fn, ok := x.Fn.(*ssa.Function)
	if !ok || fn.Parent() != x.Parent() || p.end == 0 {
		fail(p.fn, x, "need a local actor closure")
	}
	for _, v := range x.Bindings {
		if _, ok := p.bound[v].(*captureCell); ok {
			continue
		}
		if _, ok := v.(*captureCell); ok || p.localViews[v] != nil {
			continue
		}
		_, shared := p.captures[v]
		if !scalarLocal(v) && p.payloads[v] == nil && p.actorCells[v] == nil && !shared && p.records[v] == nil {
			fail(p.fn, x, "unsupported closure cell")
		}
	}
	p.closures[x] = x
	p.elided[p.block]++
}

// Scalar cells use one private slot each. After expansion only direct
// loads and stores may refer to them. Published cells use the ordinary
// relocatable heap instead.
func (l *layout) checkLocals(b *body) {
	if len(l.locals) == 0 {
		return
	}
	for _, ins := range b.code {
		if v, ok := ins.(ssa.Value); ok && b.results[v] != nil {
			continue
		}
		for _, arg := range ins.Operands(nil) {
			if _, local := l.locals[*arg]; !local {
				continue
			}
			switch x := ins.(type) {
			case *ssa.UnOp:
				if x.Op == token.MUL {
					continue
				}
			case *ssa.Store:
				if x.Addr == *arg && scalar(x.Val.Type()) {
					continue
				}
			}
			fail(b.fn, ins, "escaping private scalar cell")
		}
	}
}

// A function phi keeps the incoming edge number as a set of flags.
// Two targets still use one bit. Each input keeps its own capture
// cells or receiver fields even if the functions share a body.
type targets struct {
	flags []returnSlot
	funcs []ssa.Value
}

func (p *expansion) functionPhi(x *ssa.Phi) {
	if len(x.Edges) < 2 || p.depth != 0 || p.end == 0 {
		fail(p.fn, x, "need direct function targets in an actor")
	}
	for i, v := range x.Edges {
		if recv := p.boxes[v]; recv != nil {
			p.mergeReceiver(recv, x, i)
			continue
		}
		if p.closures[v] != nil {
			continue
		}
		fn, ok := v.(*ssa.Function)
		if !ok || fn.Pkg != p.e.root.Pkg || len(fn.FreeVars) != 0 {
			fail(p.fn, x, "unknown function target")
		}
	}
	yes := ssa.NewConst(constant.MakeBool(true), types.Typ[types.Bool])
	no := ssa.NewConst(constant.MakeBool(false), types.Typ[types.Bool])
	flags := make([]returnSlot, bits.Len(uint(len(x.Edges)-1)))
	for bit := range flags {
		inputs := make([]ssa.Value, len(x.Edges))
		for i := range inputs {
			inputs[i] = yes
			if i&(1<<bit) != 0 {
				inputs[i] = no
			}
		}
		flags[bit] = returnSlot{Value: yes, inputs: inputs}
		p.merges[p.block] = append(p.merges[p.block], &flags[bit])
	}
	p.targets[x] = &targets{flags, x.Edges}
}

// Fork at the call, after evaluating the arguments once. Each arm
// gets a separate continuation and returns into the same result slot.
func (p *expansion) indirect(call *ssa.Call, t *targets) {
	results := call.Call.Signature().Results()
	if results.Len() > 1 || results.Len() == 1 && !scalar(call.Type()) {
		fail(p.fn, call, "need void or scalar indirect return")
	}
	landing := &ssa.BasicBlock{}
	slot := &returnSlot{Value: call}
	// Split at the highest differing bit. The last subtree may be
	// smaller than the others, so skip any bits common to all its leaves.
	var split func([]ssa.Value)
	split = func(funcs []ssa.Value) {
		if len(funcs) > 1 {
			bit := bits.Len(uint(len(funcs)-1)) - 1
			head := p.block
			p.code = append(p.code, &ssa.If{Cond: &t.flags[bit]})
			p.finish()
			for _, group := range [][]ssa.Value{funcs[:1<<bit], funcs[1<<bit:]} {
				arm := &ssa.BasicBlock{}
				connect(head, arm)
				p.start(arm)
				split(group)
			}
			return
		}
		c := *call
		c.Call.Value = funcs[0]
		p.emit(&c)
		slot.inputs = append(slot.inputs, &c)
		connect(p.block, landing)
		p.code = append(p.code, &ssa.Jump{})
		p.finish()
	}
	split(t.funcs)
	p.start(landing)
	if results.Len() != 0 {
		p.merges[landing] = []*returnSlot{slot}
		p.results[call] = slot
		p.code = append(p.code, call)
	}
}

// Capturing the actor parameter can spill it into an addressable
// cell. Its identity is still known if the entry store dominates
// every use and nothing can overwrite the cell.
func (p *expansion) bindActor() {
	if p.end == 0 || len(p.fn.Params) != 1 {
		return
	}
	param := p.fn.Params[0]
	p.actors = map[ssa.Value]bool{param: true}
	for _, ins := range p.fn.Blocks[0].Instrs {
		init, ok := ins.(*ssa.Store)
		if !ok || init.Val != param {
			continue
		}
		cell, ok := init.Addr.(*ssa.Alloc)
		if !ok || cell.Block() != init.Block() {
			continue
		}
		for _, user := range *cell.Referrers() {
			if user == init {
				continue
			}
			switch x := user.(type) {
			case *ssa.DebugRef:
				continue
			case *ssa.UnOp:
				if x.Op != token.MUL {
					fail(p.fn, user, "unsupported actor load")
				}
				p.actors[x] = true
			case *ssa.MakeClosure:
			default:
				fail(p.fn, user, "mutable or escaping actor cell")
			}
			if !before(init, user) {
				fail(p.fn, user, "actor use before initialization")
			}
		}
		p.actorCells[cell] = init
	}
}

func (b *body) actorMethod(c *ssa.Call, name string) bool {
	args := c.Call.Args
	return len(args) > 0 && b.actors[args[0]] && method(c, args[0], name)
}
