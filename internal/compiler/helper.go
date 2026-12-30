package compiler

import (
	"go/token"
	"go/types"
	"slices"

	"golang.org/x/tools/go/ssa"
)

const (
	maxHelperDepth = 32
	maxHelperWork  = 1 << 16
)

// Expand local calls before choosing program counters. Each call
// gets distinct registers, even when two closures use the same method
// with different receivers. Leave the program and its use lists intact.
type expansion struct {
	payloads map[ssa.Value]*helperRecovery
	*body
	e              *emitter
	depth, work    int
	directFrames   bool
	frameParent    *continuation
	block          *ssa.BasicBlock
	startAt        int
	tuples         map[*ssa.Call][][]ssa.Value
	locals, copies map[ssa.Value][]ssa.Value
	handles        map[ssa.Value]*condition
	lockers        map[ssa.Value]*locker
	recursive      map[*ssa.Call]recursiveEdge
	actorCells     map[ssa.Value]*ssa.Store
	localViews     map[ssa.Value]*captureCell
	receivers      map[ssa.Value]*ssa.Function
	boxes          map[ssa.Value]*valueReceiver
	closures       map[ssa.Value]*ssa.MakeClosure
	targets        map[ssa.Value]*targets
}

func (e *emitter) expand(b *body) {
	b.elided = make(map[*ssa.BasicBlock]int)
	if len(e.mutexes) > 0 {
		b.mutex = map[ssa.Instruction]*mutexOp{}
	}
	b.merges = make(map[*ssa.BasicBlock][]*returnSlot)
	b.results = make(map[ssa.Value]ssa.Value)
	b.scope = make(map[ssa.Instruction]*ssa.Call)
	p := expansion{
		body: b, e: e,
		tuples:     map[*ssa.Call][][]ssa.Value{},
		locals:     map[ssa.Value][]ssa.Value{},
		copies:     map[ssa.Value][]ssa.Value{},
		recursive:  map[*ssa.Call]recursiveEdge{},
		actorCells: map[ssa.Value]*ssa.Store{},
		closures:   map[ssa.Value]*ssa.MakeClosure{},
		targets:    map[ssa.Value]*targets{},
	}
	for load, target := range b.bound {
		switch c := target.(type) {
		case *ssa.MakeClosure:
			p.closures[load] = c
		case *setupLocker:
			if p.end == 0 || e.lanes != nil {
				fail(b.fn, load.(ssa.Instruction), "need an actor without lanes for a captured Locker")
			}
			p.setLocker(load, &c.locker)
		}
	}
	g := p.order(b.fn, emptyRecovery(b.fn))
	p.bindActor()
	p.directFrames = p.directFrameActor()
	b.entry = g.first
	omit := b.choiceLiterals(g.blocks)
	p.walk(g, func(ins ssa.Instruction) {
		if omit[ins] {
			p.elided[p.block]++
			return
		}
		p.emit(ins)
	})
}

func (p *expansion) emit(ins ssa.Instruction) {
	if call, ok := ins.(*ssa.Call); ok {
		// Keep the original SSA call for operand order and use lists.
		// planLeaves resolves its target without consuming inline depth.
		if impl := p.e.replacement(call); impl != nil {
			if p.helper(call, impl) {
				p.inline(call, impl)
			} else if p.e.leaf(impl) {
				p.code = append(p.code, call)
			} else {
				fail(p.fn, call, "unsupported replacement helper")
			}
			return
		}
		if p.control(call, nil) {
			return
		}
	}
	if p.sentinel(ins, nil) || p.localRecord(ins) {
		return
	}
	switch x := ins.(type) {
	case *ssa.DebugRef:
		return
	case *ssa.Alloc:
		if p.actorCells[x] != nil || p.unusedReceiver(x) || p.bindLocalView(x) || p.bindPayload(x) {
			p.elided[p.block]++
			return
		}
	case *ssa.Store:
		if cell := p.localViews[x.Addr]; cell != nil {
			// A helper result is known only after expanding its call.
			if cell.init != x || !p.elementOperand(x.Val) {
				fail(p.fn, x, "need a slice or element address for captured view")
			}
			p.elided[p.block]++
			return
		}
		if p.actorCells[x.Addr] == x {
			p.elided[p.block]++
			return
		}
	case *ssa.UnOp:
		if tm := p.timer[timerLoad(x)]; tm != nil {
			if p.e.sharedMemory {
				p.timer[x] = tm
				p.code = append(p.code, x)
			} else {
				p.elided[p.block]++
			}
			return
		}
		if p.timerReceive(x) {
			return
		}
		if cell := p.localViews[x.X]; cell != nil {
			p.results[x] = cell.target
			p.code = append(p.code, x)
			return
		}
		if c := p.handles[x.X]; c != nil && x.Op == token.MUL && condLocker(x.X) {
			if p.end == 0 || p.e.lanes != nil {
				fail(p.fn, x, "condition locker needs an actor without lanes")
			}
			p.setLocker(x, &locker{field: c.mutex, mode: c.mode})
			if p.e.sharedMemory {
				if p.lockerReads == nil {
					p.lockerReads = map[ssa.Value]*condition{}
				}
				p.lockerReads[x.X] = c
				p.code = append(p.code, x)
			} else {
				p.elided[p.block]++
			}
			return
		}
		if id, ok := p.captures[x.X]; ok && x.Op == token.MUL && p.e.conditions[id] != nil {
			p.condHandle(x, p.e.conditions[id])
			if p.e.sharedMemory && p.end != 0 {
				p.code = append(p.code, x)
			} else {
				p.elided[p.block]++
			}
			return
		}
		// The captured binding is constant. Keep the read of
		// its captured variable as an implicit scheduling point.
		if p.end != 0 && p.omit[x] && p.staticCells[x.X] != nil {
			delete(p.omit, x)
			p.code = append(p.code, x)
			return
		}
		if p.actors[x] || p.omit[x] {
			p.elided[p.block]++
			return
		}
	case *ssa.MakeInterface:
		if p.bindLocker(x, x.X, false) || p.receiverBox(x, x) {
			p.elided[p.block]++
			return
		}
	case *ssa.MakeClosure:
		p.closure(x)
		return
	case *ssa.IndexAddr:
		if slot, ok := p.observer.columns[x.X]; ok {
			p.observeLane(x, slot)
			return
		}
		if _, fixed := x.Index.(*ssa.Const); !fixed && p.records[x.X] != nil {
			// Layout checks runtime row indices once actor IDs are known.
			p.code = append(p.code, x)
			return
		}
		if p.records.bindRow(x, p.captures) {
			p.elided[p.block]++
			return
		}
	case *ssa.FieldAddr:
		// Keep the condition attached to the address of L. Only
		// loading the immutable interface can consume this address.
		if c := p.handles[x.X]; c != nil && condLocker(x) {
			p.condHandle(x, c)
			p.elided[p.block]++
			return
		}
		if p.timer[timerField(x)] != nil {
			p.elided[p.block]++
			return
		}
		if p.records.bind(x, p.captures) {
			if id, ok := p.captures[x]; ok && p.e.conditions[id] != nil {
				delete(p.captures, x)
				p.condHandle(x, p.e.conditions[id])
			}
			p.elided[p.block]++
			return
		}
		if p.depth > 0 && p.recordRow(x.X) == nil {
			fail(p.fn, x, "dynamic field in helper")
		}
	case *ssa.Extract:
		if call, ok := x.Tuple.(*ssa.Call); ok && p.tuples[call] != nil {
			values := p.tuples[call][x.Index]
			if _, ok := x.Type().(*types.Signature); ok {
				p.closures[x] = p.closures[values[0]]
				p.elided[p.block]++
				return
			}
			if !registerValue(x.Type()) && !viewResult(x.Type()) {
				p.copies[x] = values
				p.elided[p.block]++
				return
			}
			p.results[x] = values[0]
		} else if p.depth > 0 && !channelTuple(x.Tuple) && !tableTuple(x.Tuple) && !bitPair(x.Tuple) {
			fail(p.fn, x, "unsupported helper tuple")
		}
	case *ssa.Defer:
		if p.lockerCall(x) {
			return
		}
		if p.end != 0 && p.e.indirectRecovery(x) {
			p.elided[p.block]++
			return
		}
		if p.depth == 0 && p.end != 0 && terminalPanic(x) {
			call := &ssa.Call{Call: x.Call}
			fn := x.Call.StaticCallee()
			if p.helper(call, fn) {
				p.inline(call, fn)
				return
			}
		}
	case *ssa.Call:
		if readLocker(x) && p.bindLocker(x, x.Call.Args[0], true) {
			p.elided[p.block]++
			return
		}
		if p.lockerCall(x) {
			return
		}
		if p.timerCall(x) {
			return
		}
		if op := clockOperation(x); op != noClockOp {
			if p.e.lanes != nil {
				fail(p.fn, x, "clock read needs fixed actors")
			}
			if p.clockOps == nil {
				p.clockOps = make(map[*ssa.Call]clockOp)
			}
			p.clockOps[x] = op
			if op == addOp && p.end != 0 {
				p.e.timeAdd = true
			}
			p.code = append(p.code, x)
			return
		}
		if p.condCall(x) || p.onceCall(x) {
			return
		}
		if targets := p.targets[x.Call.Value]; targets != nil {
			p.indirect(x, targets)
			return
		}
		if recv := p.boxes[x.Call.Value]; recv != nil && x.Call.IsInvoke() {
			p.invoke(x, recv)
			return
		}
		fn, _ := x.Call.Value.(*ssa.Function)
		if callback, ok := p.bound[x.Call.Value].(*ssa.Function); ok {
			fn = callback
		} else if c := p.closures[x.Call.Value]; c != nil {
			fn = c.Fn.(*ssa.Function)
		}
		_, boundClosure := p.bound[x.Call.Value].(*ssa.MakeClosure)
		if fn != nil && (boundClosure && fn.Synthetic != "" || p.helper(x, fn)) {
			p.inline(x, fn)
			return
		}
		if p.depth > 0 && p.assertions[x] == nil && !channelBuiltin(&x.Call) && !mapBuiltin(x) && !bitCall(x) && p.e.atomicCall(x, p.captures) == nil && !p.e.leaf(x.Call.StaticCallee()) {
			v := p.receiver(x)
			if v == nil || !(method(x, v, "Wait") || method(x, v, "Done") ||
				method(x, v, "Lock") || method(x, v, "Unlock") || method(x, v, "TryLock") ||
				method(x, v, "RLock") || method(x, v, "RUnlock") || method(x, v, "TryRLock") ||
				method(x, v, "Step") || method(x, v, "Choose") || method(x, v, "ChooseNamed") || method(x, v, "Index")) {
				fail(p.fn, x, "unsupported helper call")
			}
		}
	case *ssa.Phi:
		if _, ok := x.Type().(*types.Signature); ok || types.IsInterface(x.Type()) {
			p.functionPhi(x)
			return
		}
		if _, ptr := x.Type().(*types.Pointer); ptr {
			p.e.edges = true
		}
	}
	for _, operand := range ins.Operands(nil) {
		if _, col := p.observer.columns[*operand]; col {
			fail(p.fn, ins, "unsupported use of observed lane slice")
		}
		if p.actorCells[*operand] != nil {
			fail(p.fn, ins, "escaping actor cell")
		}
		if p.lockers[*operand] != nil {
			fail(p.fn, ins, "unsupported use of bound Locker")
		}
		if p.boxes[*operand] != nil {
			fail(p.fn, ins, "escaping interface receiver")
		}
		if p.closures[*operand] != nil || p.targets[*operand] != nil || p.bound[*operand] != nil {
			fail(p.fn, ins, "escaping local closure")
		}
		if id, ok := p.captures[*operand]; p.handles[*operand] != nil || ok && p.e.conditions[id] != nil {
			fail(p.fn, ins, "unsupported condition use")
		}
		if id, ok := p.captures[*operand]; ok && isOnce(p.e.types[id]) {
			fail(p.fn, ins, "need a direct Once.Do call")
		}
		if p.locals[*operand] != nil || p.copies[*operand] != nil {
			fail(p.fn, ins, "unsupported local record use")
		}
		if p.records[*operand] != nil {
			fail(p.fn, ins, "unsupported use of shared struct")
		}
	}
	p.code = append(p.code, ins)
}

func (p *expansion) receiver(call *ssa.Call) ssa.Value {
	if len(call.Call.Args) == 0 {
		return nil
	}
	v := call.Call.Args[0]
	if p.actors[v] {
		return v
	}
	if id, ok := p.captures[v]; ok && (p.e.mutexes[id] || isWaitGroup(p.e.types[id])) {
		return v
	}
	return nil
}

// Keep pure arithmetic leaves as ordinary functions. For other calls,
// specialize only on known addresses and the actor's own parameter.
func (p *expansion) helper(call *ssa.Call, fn *ssa.Function) bool {
	decl := fn
	if origin := fn.Origin(); origin != nil {
		decl = origin
	}
	closure := p.closures[call.Call.Value]
	if decl.Pkg != p.e.root.Pkg || closure == nil && len(fn.FreeVars) != 0 || len(fn.Params) != len(call.Call.Args) {
		return false
	}
	// A local contract stub may look exactly like a constant leaf.
	// Never substitute its native result for the modeled operation.
	if p.e.intrinsic == nil || p.e.intrinsic(fn) {
		fail(p.fn, call, "unsupported modeled helper")
	}
	if p.laneCalls[call] != nil {
		return true
	}
	bound := false
	for i, arg := range call.Call.Args {
		if p.lockers[arg] != nil || p.boxes[arg] != nil || i == 0 && p.receivers[arg] == fn {
			bound = true
			continue
		}
		if registerValue(arg.Type()) {
			continue
		}
		// Inlining leaves each load and store on the original address.
		// Use a saved backing and offset even for a fixed array, since
		// the helper can pause before it dereferences the argument.
		if p.end != 0 && p.e.lanes == nil && p.elementOperand(arg) {
			p.elementArgs = true
			bound = true
			continue
		}
		if _, col := p.observer.columns[arg]; col || p.handles[arg] != nil || p.copies[arg] != nil || p.end != 0 && (scalarLocal(arg) || p.callback(arg)) {
			bound = true
			continue
		}
		if c, ok := arg.(*ssa.Const); ok && p.flatRecord(c.Type()) != nil {
			bound = true
			continue
		}
		if _, ok := arg.Type().(*types.Chan); ok && p.end != 0 {
			// planChannels proves the setup binding after expansion.
			bound = true
			continue
		}
		if _, ok := arg.Type().Underlying().(*types.Map); ok {
			// planTables resolves the substituted argument to one map.
			bound = true
			continue
		}
		id, ok := p.captures[arg]
		if p.records[arg] == nil && !(ok && (registerScalar(p.e.types[id]) || atomicScalar(p.e.types[id]) != nil || isOnce(p.e.types[id]) || p.e.mutexes[id] || isWaitGroup(p.e.types[id]))) && !p.actors[arg] {
			return false
		}
		bound = true
	}
	// A call through a captured variable has no direct callee for
	// planLeaves. Expand it even if the body is purely arithmetic.
	return bound || p.bound[call.Call.Value] != nil || !p.e.leaf(fn)
}

func (p *expansion) inline(call *ssa.Call, fn *ssa.Function) {
	p.inlineTo(call, fn, call)
}

// The caller reads the original SSA instruction, even when dispatch
// has supplied a different callee and an explicit receiver argument.
func (p *expansion) inlineTo(call *ssa.Call, fn *ssa.Function, result *ssa.Call) {
	factory := false
	widths := make([]int, fn.Signature.Results().Len())
	for i := range widths {
		widths[i] = 1
		t := fn.Signature.Results().At(i).Type()
		if _, ok := t.(*types.Signature); ok && len(fn.Blocks) == 1 {
			factory = len(widths) == 1
		} else if st := p.flatRecord(t); st != nil {
			widths[i] = st.NumFields()
		} else if viewResult(t) && p.end != 0 && p.e.lanes == nil {
			p.elementArgs = true
		} else if !registerValue(t) {
			fail(p.fn, call, "unsupported helper result")
		}
	}
	cells := resultCells(fn)
	g := p.order(fn, emptyRecovery(fn) || len(cells) > 0)
	for _, block := range g.blocks {
		p.work += len(block.Instrs)
	}
	if p.depth >= maxHelperDepth || p.work > maxHelperWork {
		fail(p.fn, call, "helper expansion exceeds budget")
	}
	remaining, prefix := p.countdown(fn, call, g)
	if len(prefix) != 0 && g.ordered != nil {
		fail(fn, call, "reordered operands in recursive helper")
	}
	p.depth++
	args := map[ssa.Value]ssa.Value{}
	if c := p.closures[call.Call.Value]; c != nil {
		for i, v := range fn.FreeVars {
			args[v] = c.Bindings[i]
			if cell, ok := p.bound[c.Bindings[i]].(*captureCell); ok {
				args[v] = cell
			}
			if cell := p.localViews[c.Bindings[i]]; cell != nil {
				args[v] = cell
			}
		}
	}
	for i, param := range fn.Params {
		args[param] = call.Call.Args[i]
	}
	subst := func(v ssa.Value) ssa.Value {
		if v == nil {
			return nil
		}
		switch x := v.(type) {
		case *ssa.Function, *ssa.Const:
			return v
		case *ssa.Builtin:
			switch x.Object() {
			case types.Universe.Lookup("close"), types.Universe.Lookup("len"), types.Universe.Lookup("delete"), types.Universe.Lookup("clear"):
				return v
			}
		case *ssa.Global:
			if _, ok := p.captures[v]; ok {
				return v
			}
		}
		if arg := args[v]; arg != nil {
			return arg
		}
		fail(fn, call, "unbound helper operand")
		return nil
	}
	deferred := cells.deferred(fn)
	if r := p.payloads[call]; r != nil {
		g.recovery = r
		deferred = append(deferred, r.closure)
	}
	for _, c := range deferred {
		if r := cells.recovery(c); r != nil {
			if g.recovery != nil || p.end == 0 {
				fail(fn, c, "need a single recovery in an actor helper")
			}
			g.recovery = r
		}
	}
	if p.end != 0 && g.recovery == nil && emptyRecovery(fn) {
		first := true
		for _, ins := range fn.Blocks[0].Instrs {
			d, ok := ins.(*ssa.Defer)
			if !ok {
				continue
			}
			// A missing-panic check registered first runs last. On an
			// ordinary return it can then panic directly into the caller.
			if first {
				if checked := p.e.replacementPanic(d); checked.test == token.EQL {
					g.recovery = &helperRecovery{discard: d, missing: checked.site}
				}
			}
			first = false
			if p.e.discardRecovery(d) {
				if g.recovery != nil {
					fail(fn, d, "need one discarded recovery per helper")
				}
				g.recovery = &helperRecovery{discard: d}
			}
		}
	}
	var pending []*resultDefer
	assertions, omit := p.helperLiterals(g, args)
	var phis []*ssa.Phi
	lane := p.laneCalls[call]
	var scan *laneScan
	var emit func(ssa.Instruction)
	emit = func(ins ssa.Instruction) {
		if omit[ins] {
			if view, ok := ins.(*ssa.Slice); ok {
				args[view] = view
			}
			p.elided[p.block]++
			return
		}
		if scan != nil && p.scanInstruction(scan, ins, args) {
			return
		}
		if lane != nil {
			if store, ok := ins.(*ssa.Store); ok && lane.stores[store] {
				p.elided[p.block]++
				return
			}
			if v, ok := ins.(ssa.Value); ok {
				if replacement, folded := lane.values[v]; folded {
					args[v] = replacement
					p.elided[p.block]++
					return
				}
			}
		}
		if p.sentinel(ins, args) {
			return
		}
		var copyIns ssa.Instruction
		switch x := ins.(type) {
		case *ssa.DebugRef:
			return
		case *ssa.Phi:
			if !registerScalar(x.Type()) {
				fail(fn, x, "non-scalar helper phi")
			}
			c := *x
			c.Edges = slices.Clone(x.Edges)
			phis = append(phis, &c)
			args[x] = &c
			p.emit(&c)
			return
		case *ssa.Jump:
			c := *x
			copyIns = &c
		case *ssa.If:
			c := *x
			copyIns = &c
		case *ssa.Alloc:
			if cells[x] != nil {
				p.elided[p.block]++
				return
			}
			if cell := p.capturedRow(x); cell != nil {
				args[x] = cell
				p.elided[p.block]++
				return
			}
			if cell := p.capturedParam(x, args); cell != nil {
				args[x] = cell
				p.elided[p.block]++
				return
			}
			if p.unusedReceiver(x) {
				args[x] = x
				p.elided[p.block]++
				return
			}
			if p.end == 0 || !scalarLocal(x) && (x.Heap || p.flatRecord(x.Type().(*types.Pointer).Elem()) == nil) {
				fail(fn, x, "unsupported helper allocation")
			}
			c := *x
			copyIns = &c
		case *ssa.MakeClosure:
			if slices.Contains(deferred, x) {
				p.elided[p.block]++
				return
			}
			c := *x
			c.Bindings = slices.Clone(x.Bindings)
			copyIns = &c
		case *ssa.MakeInterface:
			if _, ok := onlyUser(x).(*ssa.Panic); !ok {
				c := *x
				c.X = subst(x.X)
				if !p.bindLocker(&c, c.X, false) && !p.receiverBox(&c, x) {
					fail(fn, x, "unsupported boxed helper value")
				}
				args[x] = &c
			}
			p.elided[p.block]++
			return
		case *ssa.ChangeInterface:
			if !NilPanicOperand(x) {
				fail(fn, x, "unsupported interface change")
			}
			p.elided[p.block]++
			return
		case *ssa.Panic:
			c := *x
			if p.end != 0 && IsNilPanic(x) {
				p.recordNilPanic(&c)
				p.emit(&c)
				return
			}
			box := p.panicBox(x)
			p.recordPanic(&c, subst(box.X))
			p.emit(&c)
			return
		case *ssa.Select:
			if x.Blocking {
				fail(fn, x, "need a select with default in helper")
			}
			// Operand substitution rewrites the channel and send value
			// inside each state. Never change the callee's SSA.
			c := *x
			c.States = make([]*ssa.SelectState, len(x.States))
			for i, state := range x.States {
				s := *state
				c.States[i] = &s
			}
			copyIns = &c
		case *ssa.Send:
			c := *x
			copyIns = &c
		case *ssa.MakeMap:
			c := *x
			copyIns = &c
		case *ssa.MapUpdate:
			c := *x
			copyIns = &c
		case *ssa.Lookup:
			c := *x
			copyIns = &c
		case *ssa.Range:
			if _, ok := x.X.Type().Underlying().(*types.Map); !ok {
				fail(fn, x, "need a map range in helper")
			}
			c := *x
			copyIns = &c
		case *ssa.Next:
			if x.IsString {
				fail(fn, x, "need a map iterator in helper")
			}
			c := *x
			copyIns = &c
		case *ssa.ChangeType:
			_, channel := x.Type().(*types.Chan)
			_, table := x.Type().Underlying().(*types.Map)
			if !channel && !table && !registerScalar(x.Type()) {
				fail(fn, x, "unsupported helper type change")
			}
			c := *x
			copyIns = &c
		case *ssa.Extract:
			c := *x
			copyIns = &c
		case *ssa.Field:
			c := *x
			copyIns = &c
		case *ssa.Slice:
			if !viewResult(x.Type()) {
				fail(fn, x, "unsupported helper slice")
			}
			c := *x
			copyIns = &c
		case *ssa.IndexAddr:
			c := *x
			copyIns = &c
		case *ssa.FieldAddr:
			c := *x
			copyIns = &c
		case *ssa.UnOp:
			if cell, ok := args[x.X].(*captureCell); ok && x.Op == token.MUL {
				args[x] = cell.target
				p.elided[p.block]++
				return
			}
			if x.Op == token.MUL && p.actorCells[args[x.X]] != nil {
				args[x] = p.fn.Params[0]
				p.elided[p.block]++
				return
			}
			if cell := cells[x.X]; cell != nil {
				args[x] = cell.load(x)
				p.elided[p.block]++
				return
			}
			id, captured := p.captures[args[x.X]]
			lockerLoad := x.Op == token.MUL && p.handles[args[x.X]] != nil && condLocker(args[x.X])
			if !lockerLoad && !(captured && (p.e.conditions[id] != nil || p.e.channels[id] != nil || p.e.tables[id] != nil)) && !registerScalar(x.Type()) && !(x.Op == token.MUL && scalarRow(x.Type())) && timerLoad(x) == nil && afterCall(x) == nil && !channelTuple(x) && !signalReceive(x) && p.locals[args[x.X]] == nil {
				fail(fn, x, "unsupported helper load")
			}
			c := *x
			copyIns = &c
		case *ssa.BinOp:
			if !registerScalar(x.X.Type()) || !registerScalar(x.Y.Type()) {
				fail(fn, x, "non-scalar helper arithmetic")
			}
			switch x.Op {
			case token.ADD, token.SUB, token.MUL, token.AND, token.OR, token.XOR, token.AND_NOT, token.EQL, token.NEQ, token.LSS, token.LEQ, token.GTR, token.GEQ:
			case token.SHL, token.SHR:
				if !wordType(x.X.Type()) || x.Parent() != fn {
					fail(fn, x, "need integer shift outside deferred adjustments")
				}
				if scan != nil && x.Y != scan.index {
					fail(fn, x, "need a nonnegative scan index for shift")
				}
			case token.QUO, token.REM:
				if !wordType(x.X.Type()) || x.Parent() != fn {
					fail(fn, x, "need integer division outside deferred adjustments")
				}
				if n, ok := staticIndex(x.Y); scan != nil && (!ok || n == 0) {
					fail(fn, x, "need a positive constant divisor in scan")
				}
			default:
				fail(fn, x, "unsupported helper arithmetic")
			}
			c := *x
			copyIns = &c
		case *ssa.Convert:
			if !wordType(x.X.Type().Underlying()) || !wordType(x.Type().Underlying()) {
				fail(fn, x, "unsupported helper conversion")
			}
			c := *x
			copyIns = &c
		case *ssa.Store:
			if cell, ok := args[x.Addr].(*captureCell); ok && cell.init == x {
				if cell.target == nil {
					target := subst(x.Val)
					if p.recordRow(target) == nil && p.records[target] == nil {
						fail(fn, x, "need an address in a fixed record array")
					}
					cell.target = target
				}
				p.elided[p.block]++
				return
			}
			if cell := cells[x.Addr]; cell != nil {
				cell.block, cell.value = x.Block(), subst(x.Val)
				p.elided[p.block]++
				return
			}
			if !registerScalar(x.Val.Type()) && !scalarRow(x.Val.Type()) && p.locals[args[x.Addr]] == nil {
				fail(fn, x, "non-scalar helper store")
			}
			c := *x
			copyIns = &c
		case *ssa.Call:
			if p.e.replacement(x) == nil && p.control(x, subst) {
				return
			}
			if builtin(x) == "len" {
				if _, column := p.observer.columns[args[x.Call.Args[0]]]; column {
					fail(fn, x, "need a bounded scan of the observed column")
				}
			}
			c := *x
			if p.e.directTarget(x) == fn {
				p.recursive[&c] = recursiveEdge{x, remaining - 1}
			}
			if a := assertions[x]; a != nil {
				for i, v := range a.args {
					a.args[i] = subst(v)
				}
				p.e.bindAssertion(p.body, &c, a)
			}
			c.Call.Args = slices.Clone(x.Call.Args)
			copyIns = &c
		case *ssa.Defer:
			c := *x
			if r := g.recovery; r != nil && r.discard == x {
				if p.unwind == nil {
					p.unwind = make(map[*ssa.Defer]*resultDefer)
				}
				p.unwind[&c] = &resultDefer{recovery: r}
			}
			if closure, ok := x.Call.Value.(*ssa.MakeClosure); ok && len(deferred) > 0 {
				if r := g.recovery; r != nil && r.payload != nil && r.closure != closure {
					fail(fn, x, "extra closure in a payload helper")
				}
				var d *resultDefer
				if r := g.recovery; r != nil && r.closure == closure {
					for _, earlier := range pending {
						if len(earlier.cells) != 0 {
							fail(fn, x, "result adjustment after recovery")
						}
					}
					d = &resultDefer{closure: closure, recovery: r}
				} else {
					d = p.bindResultDefer(closure, cells, args)
				}
				pending = append(pending, d)
				if p.unwind == nil {
					p.unwind = make(map[*ssa.Defer]*resultDefer)
				}
				p.unwind[&c] = d
				p.scope[&c] = call
				p.code = append(p.code, &c)
				p.elided[p.block]++
				return
			}
			c.Call.Args = slices.Clone(x.Call.Args)
			copyIns = &c
			p.scope[copyIns] = call
		case *ssa.RunDefers:
			if len(deferred) > 0 {
				for _, d := range slices.Backward(pending) {
					if r := d.recovery; r != nil {
						if r.assign {
							cell := cells[r.closure.Bindings[0]]
							cell.block, cell.value = x.Block(), recoveryValue(false)
						}
						continue
					}
					p.runResultDefer(x, d, args, subst, emit)
				}
				p.elided[p.block]++
			}
			c := *x
			copyIns = &c
			p.scope[copyIns] = call
		default:
			fail(fn, ins, "unsupported helper instruction")
		}
		for _, operand := range copyIns.Operands(nil) {
			*operand = subst(*operand)
		}
		if v, ok := ins.(ssa.Value); ok {
			args[v] = copyIns.(ssa.Value)
		}
		p.emit(copyIns)
	}
	returns := func(ret *ssa.Return) []ssa.Value {
		var out []ssa.Value
		for i, v := range ret.Results {
			value := subst(v)
			// After substitution a parameter or a closure binding can
			// name a caller's allocation. Keep that cell through return.
			if elementPointer(v.Type()) && !scalarLocal(value) && !p.elementOperand(value) {
				if _, ok := p.e.scalarCapture(p.body, value); !ok {
					fail(fn, ret, "need an element address or scalar cell")
				}
			}
			// Check every closure here, even if the caller omits its
			// Extract. The binding stays local to this invocation.
			_, closure := v.Type().(*types.Signature)
			if closure && p.closures[value] == nil {
				fail(fn, ret, "need a known closure result")
			}
			if registerValue(v.Type()) || closure || viewResult(v.Type()) {
				out = append(out, value)
				continue
			}
			values := p.fieldsOf(value)
			if len(values) != widths[i] {
				fail(fn, ret, "unknown returned record")
			}
			out = append(out, values...)
		}
		return out
	}
	var results []ssa.Value
	for _, ins := range prefix {
		emit(ins)
	}
	p.expandLaneRange(g, args, emit)
	scan = p.orderedScan(g, args)
	framed := false
	if fn == p.e.frame {
		// countdown proves a decreasing argument at every direct
		// recursive edge before the call receives a remaining depth.
		_, recursive := p.recursive[call]
		direct := p.depth == 1 || recursive && p.frameParent != nil
		if p.end == 0 || !direct || p.e.lanes != nil || call.Call.Value != fn || len(widths) == 0 {
			fail(p.fn, call, "explicit frame needs a direct actor call with results")
		}
		results = p.frameCall(call, g, remaining, args, cells, emit, returns)
		framed = true
		for _, slot := range results {
			if !registerScalar(slot.Type()) && !elementPointer(slot.Type()) {
				fail(p.fn, call, "explicit frame needs scalar or element address result slots")
			}
		}
	} else if r := g.recovery; r != nil && r.missing != nil {
		// RunDefers consumes the helper's registrations. Only a
		// recovered panic can resume the caller. Every ordinary return
		// now raises the failure at the deferred assertion's site.
		p.panicCall(g, func(ins ssa.Instruction) {
			if _, ok := ins.(*ssa.Return); ok {
				p.code = append(p.code, p.copyPanic(r.missing))
				return
			}
			emit(ins)
		})
		r.landing = p.block
	} else if g.recovery != nil {
		// Even a straight-line helper can return at its caller's
		// landing block via an inner call's panic.
		results = p.branch(call, g, emit, returns)
	} else if len(widths) == 0 && p.end != 0 && g.panics() {
		p.panicCall(g, emit)
	} else if body, removed := g.straight(args); body != nil {
		p.elided[p.block] += removed
		ret, ok := body[len(body)-1].(*ssa.Return)
		if !ok {
			fail(p.fn, call, "need a returning helper")
		}
		for _, ins := range body[:len(body)-1] {
			emit(ins)
		}
		results = returns(ret)
		// Keep charging returns and removed calls against the loop budget.
		p.elided[p.block] += 2
		if len(widths) == 1 && (factory || registerValue(call.Type()) || viewResult(call.Type())) {
			p.elided[p.block]--
		}
	} else {
		results = p.branch(call, g, emit, returns)
	}
	if p.e.observeCall != nil {
		p.e.observeCall(fn, framed)
	}
	// A back edge can name a register defined later in this call.
	for _, phi := range phis {
		for i, v := range phi.Edges {
			phi.Edges[i] = subst(v)
		}
	}
	p.depth--
	switch len(widths) {
	case 0:
	case 1:
		if factory {
			p.closures[result] = p.closures[results[0]]
			p.elided[p.block]++
			return
		}
		if !registerValue(call.Type()) && !viewResult(call.Type()) {
			p.copies[result] = results
			return
		}
		p.results[result] = results[0]
		p.code = append(p.code, result)
	default:
		// Each Extract takes its value from this invocation. The
		// tuple itself needs no storage, even across a suspension.
		for _, n := range widths {
			p.tuples[result] = append(p.tuples[result], results[:n:n])
			results = results[n:]
		}
	}
}
