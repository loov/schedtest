package compiler

import (
	"fmt"
	"go/constant"
	"go/token"
	"go/types"
	"maps"
	"runtime"
	"slices"

	"golang.org/x/tools/go/ssa"
)

// Specialize known paths and leave case-dependent scalar work in the
// machine constructor. The search itself never executes setup.
type setup struct {
	*emitter
	values           map[ssa.Value]ssa.Value
	boundCells       map[ssa.Value]ssa.Value
	helpers          []*ssa.Function
	views            setupViews
	copies           map[ssa.Value][]ssa.Value
	arrays           map[int]*laneArray
	channelCells     []*ssa.Alloc
	made             map[*ssa.MakeChan]*channel
	condInit         map[*ssa.Call]bool
	named            []*ssa.Alloc
	lastRegistration token.Pos
	budget           int
	words            int64
}

func (e *emitter) setup(invariant *ssa.Function, globals []Global) {
	fn := e.root
	if len(fn.Blocks) == 0 || len(fn.Params) < 1 || len(fn.Params) > 2 || len(fn.FreeVars) != 0 {
		fail(fn, nil, "need a closed setup")
	}
	e.conditions = map[int]*condition{}
	e.channels = map[int]*channel{}
	e.mutexes = map[int]bool{}
	e.initialIndex = map[scalarCell]int{}
	s := setup{
		emitter:  e,
		values:   map[ssa.Value]ssa.Value{fn.Params[0]: fn.Params[0]},
		views:    setupViews{values: map[ssa.Value]setupView{}, cells: map[ssa.Value]*viewCell{}},
		copies:   map[ssa.Value][]ssa.Value{},
		condInit: map[*ssa.Call]bool{},
		made:     map[*ssa.MakeChan]*channel{},
		budget:   1 << 16,
	}
	s.initGlobals(globals)
	if len(fn.Params) == 2 {
		param := fn.Params[1]
		s.bindCase(param)
		if invariant != nil {
			// The model registers the input method before the setup's
			// explicit checks. Its receiver aliases the actors' slots.
			decl := invariant
			if origin := invariant.Origin(); origin != nil {
				decl = origin
			}
			if decl.Pkg != fn.Pkg || decl.Synthetic != "" || len(invariant.Params) != 1 ||
				!types.Identical(invariant.Params[0].Type(), param.Type()) || s.records[param] == nil {
				fail(fn, nil, "need a direct case invariant on a local pointer receiver")
			}
			b := newBody()
			b.fn, b.site, b.suffix = invariant, site(invariant, invariant.Pos()), "0"
			b.records[invariant.Params[0]] = s.records[param]
			e.checks = append(e.checks, b)
		}
	}
	s.run(fn)
	if e.groupSize != nil && e.lanes != nil {
		fail(fn, e.lanes.at, "need fixed group size for lanes")
	}
	for _, cell := range s.channelCells {
		if _, ok := s.fields[cell]; !ok {
			fail(fn, cell, "uninitialized channel")
		}
	}
	// A closure can capture a channel variable before setup assigns
	// it. Resolve those reads only after every cell has its binding.
	for b := range s.bodies {
		for free, cell := range b.staticCells {
			if _, ok := cell.Type().(*types.Pointer).Elem().(*types.Chan); ok {
				b.captures[free] = s.fields[cell]
			}
		}
	}
	for _, c := range e.conditions {
		if c.mutex < 0 || s.lanes != nil {
			fail(fn, c.site, "need a fixed condition without symmetric lanes")
		}
	}
	if s.lanes != nil {
		for id := range e.mutexes {
			if isRWMutex(e.types[id]) {
				fail(fn, s.lanes.at, "announced writer needs stable actor IDs")
			}
		}
	}
	s.bindGlobals()
	if s.lanes != nil && len(s.tables) != 0 {
		fail(fn, s.lanes.at, "need map storage outside lanes")
	}
	s.planLanes()
	e.waitBudget = map[int]int{}
	for id, t := range e.types {
		if isWaitGroup(t) {
			n, ok := staticIndex(e.initial(scalarCell{field: id}, types.Typ[types.Int32]))
			if !ok {
				fail(fn, nil, "unknown WaitGroup count")
			}
			e.waitBudget[id] = n
		}
	}
	if len(e.groups) == 0 && len(fn.Params) != 2 {
		fail(fn, nil, "no actor")
	}
}

// Consecutive registrations at one call site can share code and a
// frame layout only if every capture names exactly the same storage.
// Each actor still has its own frame, label and global actor index.
func (s *setup) register(site token.Pos, b *body) {
	if s.groupSize == nil && site.IsValid() && site == s.lastRegistration {
		prev := s.groups[len(s.groups)-1]
		if b.fn == prev.fn && maps.Equal(b.captures, prev.captures) && maps.Equal(b.bound, prev.bound) && maps.Equal(b.staticCells, prev.staticCells) &&
			maps.Equal(b.records, prev.records) && maps.Equal(b.views, prev.views) {
			prev.end = b.end
			return
		}
	}
	s.lastRegistration = site
	s.groups = append(s.groups, b)
}

func (s *setup) value(at ssa.Instruction, v ssa.Value) ssa.Value {
	if v == nil {
		return nil
	}
	switch x := v.(type) {
	case *ssa.Global:
		if _, ok := s.fields[x]; !ok {
			fail(s.root, at, "need a known package-local scalar global")
		}
		return x
	case *ssa.Function, *ssa.Const, *ssa.Builtin:
		return v
	}
	if known := s.values[v]; known != nil {
		return known
	}
	fail(s.root, at, "unknown setup operand")
	return nil
}

func (s *setup) charge(at ssa.Instruction, n int) {
	s.budget -= n
	if s.budget < 0 {
		fail(s.root, at, "setup exceeds expansion budget")
	}
}

// The root and each helper have their own control flow and values.
// All of them consume the same expansion and storage budgets.
func (s *setup) run(fn *ssa.Function) ssa.Value {
	ordered, checks := s.operands(fn)
	if len(checks) != 0 {
		fail(fn, checks[0], "setup operand needs a runtime order check")
	}
	g := invocation{ordered: ordered}
	var pred *ssa.BasicBlock
	block := fn.Blocks[0]
	var incoming []ssa.Value
	for {
		ins := g.code(block)
		s.charge(ins[len(ins)-1], len(ins))
		// Read every operand from the previous iteration before replacing
		// any phi. This also preserves allocation identity around a back edge.
		edge := slices.Index(block.Preds, pred)
		incoming = incoming[:0]
		for _, at := range ins {
			phi, ok := at.(*ssa.Phi)
			if !ok {
				break
			}
			if pred == nil {
				// The emitted branch already selected the incoming edge.
				incoming = append(incoming, s.value(phi, phi))
			} else {
				incoming = append(incoming, s.value(phi, phi.Edges[edge]))
			}
		}
		for i, v := range incoming {
			s.values[ins[i].(*ssa.Phi)] = v
		}
		for _, at := range ins[len(incoming) : len(ins)-1] {
			if _, debug := at.(*ssa.DebugRef); debug {
				continue
			}
			s.specialize(at)
		}
		pred = block
		switch x := ins[len(ins)-1].(type) {
		case *ssa.Return:
			if len(x.Results) == 0 {
				return nil
			}
			v := s.value(x, x.Results[0])
			if len(x.Results) != 1 || s.records[v] == nil {
				fail(fn, x, "constructor must return a known setup record")
			}
			return v
		case *ssa.Jump:
			block = pred.Succs[0]
		case *ssa.If:
			cond := s.value(x, x.Cond)
			if _, ok := cond.(*caseValue); ok {
				block = s.branch(block, &g)
				pred = nil
				continue
			}
			c, ok := cond.(*ssa.Const)
			if !ok || c.Value == nil || c.Value.Kind() != constant.Bool {
				fail(s.root, x, "unknown setup condition")
			}
			block = pred.Succs[1]
			if constant.BoolVal(c.Value) {
				block = pred.Succs[0]
			}
		default:
			fail(s.root, x, "unsupported setup exit")
		}
	}
}

// Each visit needs fresh addresses, channels and closure bindings. Clone
// operand slices before substituting so other users of the SSA still see
// the original code.
func (s *setup) specialize(at ssa.Instruction) {
	if c, ok := at.(*ssa.Call); ok && s.controlled(c) {
		fail(s.root, c, "configured call in setup")
	}
	if s.lanes != nil {
		switch at.(type) {
		case *ssa.UnOp, *ssa.Call, *ssa.MakeClosure:
		default:
			fail(s.root, at, "lane declarations must finish setup")
		}
	}
	start := len(s.types)
	var ins ssa.Instruction
	switch x := at.(type) {
	case *ssa.Alloc:
		s.constructorCell(x)
		if s.boundCells[x] != nil {
			s.values[x] = x
			return
		}
		c := *x
		ins = &c
	case *ssa.MakeMap:
		c := *x
		ins = &c
	case *ssa.MapUpdate:
		c := *x
		ins = &c
	case *ssa.Send:
		s.prefill(x, s.value(x, x.Chan), s.value(x, x.X))
		return
	case *ssa.MakeChan:
		c := *x
		ins = &c
	case *ssa.ChangeType:
		c := *x
		ins = &c
	case *ssa.MakeInterface:
		c := *x
		ins = &c
	case *ssa.MakeClosure:
		c := *x
		c.Bindings = slices.Clone(x.Bindings)
		ins = &c
	case *ssa.Call:
		c := *x
		if impl := s.replacement(x); impl != nil {
			c.Call.Value = impl
		} else if newCond(x) {
			store, ok := onlyUser(x).(*ssa.Store)
			if !ok || store.Val != x {
				fail(s.root, x, "need one setup cell for sync.NewCond")
			}
		}
		c.Call.Args = slices.Clone(x.Call.Args)
		ins = &c
	case *ssa.IndexAddr:
		c := *x
		ins = &c
	case *ssa.Field:
		if v, ok := s.value(at, x.X).(*caseValue); ok {
			s.values[x] = v.field(x.Field)
			return
		}
		fail(s.root, x, "unknown setup field")
	case *ssa.Index:
		if v, ok := s.value(at, x.X).(*caseValue); ok {
			if i, ok := staticIndex(s.value(at, x.Index)); ok {
				if a, ok := v.typ.Underlying().(*types.Array); ok && int64(i) < a.Len() {
					s.values[x] = v.element(i)
					return
				}
			}
		}
		fail(s.root, x, "unknown setup index")
	case *ssa.FieldAddr:
		if condLocker(x) {
			store, ok := onlyUser(x).(*ssa.Store)
			if !ok || store.Addr != x {
				fail(s.root, x, "condition locker address must be initialized directly")
			}
		}
		c := *x
		ins = &c
	case *ssa.Slice:
		c := *x
		ins = &c
	case *ssa.Store:
		if s.boundCells[x.Addr] != nil {
			return
		}
		c := *x
		ins = &c
	case *ssa.UnOp:
		if target := s.binding(x, x.X); target != nil {
			s.values[x] = target
			return
		}
		c := *x
		ins = &c
	case *ssa.BinOp:
		c := *x
		ins = &c
	case *ssa.Convert:
		c := *x
		ins = &c
	default:
		fail(s.root, at, fmt.Sprintf("unsupported setup operation %T", at))
	}
	for _, arg := range ins.Operands(nil) {
		*arg = s.value(at, *arg)
	}
	if call, ok := ins.(*ssa.Call); ok && s.setupHelper(at.(*ssa.Call), call.Call.Args) {
		return
	}
	if v, ok := at.(ssa.Value); ok {
		if c := s.fold(ins); c != nil {
			s.values[v] = c
			return
		}
		s.values[v] = ins.(ssa.Value)
	}
	s.emit(ins)
	// A short loop can allocate many large arrays or register groups
	// faster than it consumes the instruction budget.
	for _, t := range s.types[start:] {
		switch x := t.(type) {
		case *types.Array:
			if x.Len() > 1<<16 {
				fail(s.root, at, "setup array too large")
			}
			s.words += x.Len()
		default:
			s.words++
		}
	}
	if x, ok := ins.(*ssa.MakeChan); ok {
		n, ok := channelBound(x)
		if !ok {
			fail(s.root, at, "need bounded channel capacity")
		}
		s.words += int64(n)
	}
	if s.words > 1<<18 || len(s.types) > 1024 || len(s.labels) > 1024 || len(s.checks) > 1024 {
		fail(s.root, at, "setup exceeds fixed layout budget")
	}
}

func (s *setup) fold(ins ssa.Instruction) ssa.Value {
	if ch, ok := ins.(*ssa.MakeChan); ok {
		if size, ok := ch.Size.(*caseValue); ok {
			s.channelSize(ch, size)
		}
		return nil
	}
	if convert, ok := ins.(*ssa.ChangeType); ok {
		if _, channel := convert.Type().(*types.Chan); !channel || s.setupChannel(convert.X) == nil {
			fail(s.root, convert, "need a known channel for setup direction change")
		}
		return convert
	}
	if box, ok := ins.(*ssa.MakeInterface); ok {
		return s.boxLocker(box, box.X, false)
	}
	if load, ok := ins.(*ssa.UnOp); ok && load.Op == token.MUL {
		if _, ok := load.Type().Underlying().(*types.Map); ok {
			m := s.setupTable(load, load.X)
			s.fields[load] = m.id
			return load
		}
		if s.setupChannel(load) != nil {
			return load
		}
		if id, ok := s.fields[load.X]; ok && s.conditions[id] != nil {
			if syncType(s.types[id], "Cond") {
				fail(s.root, load, "cannot copy a condition field")
			}
			if s.conditions[id].mutex < 0 {
				fail(s.root, load, "uninitialized condition")
			}
			return load
		}
	}
	if call, ok := ins.(*ssa.Call); ok {
		if clockOperation(call) == nowOp {
			return call
		}
		if method(call, s.root.Params[0], "Group") || method(call, s.root.Params[0], "Go") {
			return nil
		}
		if readLocker(call) {
			return s.boxLocker(call, call.Call.Args[0], true)
		}
		if newCond(call) {
			return call
		}
		if len(call.Call.Args) == 1 {
			if ch := s.setupChannel(call.Call.Args[0]); ch != nil {
				switch builtin(call) {
				case "close":
					if ch.closes {
						fail(s.root, call, "setup close of closed channel")
					}
					ch.closedInitially, ch.closes = true, true
					return call
				case "len":
					return ssa.NewConst(constant.MakeInt64(int64(len(ch.initial))), call.Type())
				case "cap":
					if ch.size != nil {
						return &caseValue{s.root.Params[1], call.Type(), "int(" + ch.size.expr + ")"}
					}
					return ssa.NewConst(constant.MakeInt64(int64(ch.bound)), call.Type())
				}
			}
			if load, ok := call.Call.Args[0].(*ssa.UnOp); ok {
				if id, ok := s.fields[load.X]; ok && s.conditions[id] != nil && (method(call, load, "Signal") || method(call, load, "Broadcast")) {
					// Setup runs before any actor can wait.
					return call
				}
			}
		}
		if s.addWaitGroup(call) {
			return call
		}
		if op := s.atomicCall(call, s.fields); op != nil {
			switch op.kind {
			case "Load":
				return s.initial(scalarCell{field: op.field}, call.Type())
			case "Store":
				v := call.Call.Args[1]
				s.expr(call, v)
				s.initialize(setupView{field: op.field}, v)
				return call
			default:
				fail(s.root, call, "need an atomic load or store in setup")
			}
		}
	}
	for _, operand := range ins.Operands(nil) {
		if _, ok := (*operand).(*caseValue); ok {
			return s.compute(ins)
		}
	}
	operand := func(v ssa.Value) constant.Value {
		c, ok := v.(*ssa.Const)
		if !ok || (!scalar(v.Type()) && !namedIndex(v.Type())) || c.Value == nil {
			fail(s.root, ins, "need constant setup operand")
		}
		return c.Value
	}
	switch x := ins.(type) {
	case *ssa.Call:
		if fn, ok := x.Call.Value.(*ssa.Function); ok && len(s.root.Params) == 2 && s.leaf(fn) {
			return s.compute(x)
		}
		switch builtin(x) {
		case "len", "cap":
			v := x.Call.Args[0]
			if r, ok := s.views.values[v]; ok && !r.element && !r.array {
				end := r.high
				if builtin(x) == "cap" {
					end = r.limit
				}
				return ssa.NewConst(constant.MakeInt64(int64(end-r.low)), x.Type())
			}
			fail(s.root, x, "unknown setup slice bounds")
		}
	case *ssa.UnOp:
		if x.Op == token.MUL {
			if !scalar(x.Type()) {
				if r := s.records[x.X]; r != nil {
					s.charge(x, r.end-r.slot)
				}
				return nil
			}
			if id, ok := s.fields[x.X]; ok && scalar(s.types[id]) {
				return s.initial(scalarCell{field: id}, x.Type())
			}
			if r, ok := s.views.values[x.X]; ok && r.element {
				return s.initial(scalarCell{r.field, r.low}, x.Type())
			}
			fail(s.root, x, "unknown scalar setup address")
		}
		switch x.Op {
		case token.SUB, token.XOR, token.NOT:
			return setupConstant(constant.UnaryOp(x.Op, operand(x.X), 0), x.Type())
		default:
			fail(s.root, x, "unsupported setup unary operation")
		}
	case *ssa.Convert:
		if !integer(x.X.Type()) || !integer(x.Type()) {
			fail(s.root, x, "need integer setup conversion")
		}
		return setupConstant(operand(x.X), x.Type())
	case *ssa.BinOp:
		a, b := operand(x.X), operand(x.Y)
		op := x.Op
		switch op {
		case token.EQL, token.NEQ, token.LSS, token.LEQ, token.GTR, token.GEQ:
			return ssa.NewConst(constant.MakeBool(constant.Compare(a, op, b)), x.Type())
		}
		if !integer(x.Type()) && !namedIndex(x.Type()) {
			fail(s.root, x, "need integer setup arithmetic")
		}
		switch op {
		case token.ADD, token.SUB, token.MUL, token.AND, token.OR, token.XOR, token.AND_NOT:
		case token.QUO, token.REM:
			if constant.Sign(b) == 0 {
				fail(s.root, x, "division by zero during setup")
			}
			if op == token.QUO {
				op = token.QUO_ASSIGN
			}
		default:
			fail(s.root, x, "unsupported setup arithmetic")
		}
		return setupConstant(constant.BinaryOp(a, op, b), x.Type())
	}
	return nil
}

func namedIndex(t types.Type) bool {
	n, ok := types.Unalias(t).(*types.Named)
	return ok && types.Identical(n.Underlying(), types.Typ[types.Int])
}

func integer(t types.Type) bool {
	b, ok := t.(*types.Basic)
	return ok && b.Info()&types.IsInteger != 0
}

// Untyped arithmetic in go/constant has arbitrary precision. Truncate
// after each operation, before testing a branch or using an array index.
func setupConstant(v constant.Value, t types.Type) *ssa.Const {
	if integer(t) || namedIndex(t) {
		bits := uint(types.SizesFor("gc", runtime.GOARCH).Sizeof(t)) * 8
		modulus := constant.Shift(constant.MakeInt64(1), token.SHL, bits)
		mask := constant.BinaryOp(modulus, token.SUB, constant.MakeInt64(1))
		v = constant.BinaryOp(v, token.AND, mask)
		if t.Underlying().(*types.Basic).Info()&types.IsUnsigned == 0 && constant.BitLen(v) == int(bits) {
			v = constant.BinaryOp(v, token.SUB, modulus)
		}
	}
	return ssa.NewConst(v, t)
}
