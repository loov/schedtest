package compiler

import (
	"fmt"
	"go/constant"
	"go/token"
	"go/types"

	"golang.org/x/tools/go/ssa"
)

type closure struct {
	fn       *ssa.Function
	captures []*cell
}

type entry struct {
	closure
	call  *ssa.Call
	label string
}

type cell struct {
	table                  *table
	register               ssa.Value
	initialNow             bool
	columns                []*cell
	indexValue             ssa.Value
	backing                *cell
	indices                uint
	shift                  int
	subscript              string
	selection              string
	locker, reader         *cell
	input                  string
	body                   closure
	byActor                []*ssa.Function
	tryReaders             string
	local, private, handle bool
	stacked                bool
	indexed                bool
	length                 *cell
	ch                     *channel
	target                 *cell
	array                  bool
	offset                 int
	members                []*cell
	label                  string
	field                  string
	typ                    types.Type
	initial                *ssa.Const
}

func (c *compiler) setup(setup *ssa.Function, cfg Config, start, group types.Object, conditions map[types.Object]condition) error {
	c.cells = map[ssa.Value]*cell{}
	c.observers = map[*ssa.Function]bool{}
	c.checkCost = map[*ssa.Function]int{}
	if len(setup.Blocks) == 0 ||
		len(setup.Params) < 1 ||
		len(setup.Params) > 2 ||
		setup.Signature.Results().Len() != 0 ||
		len(setup.FreeVars) != 0 ||
		setup.TypeParams().Len() != 0 {
		return at(setup, setup.Pos(), "need a closed scenario setup")
	}
	c.constants = map[ssa.Value]*ssa.Const{}
	scope := setup.Prog.ImportedPackage("github.com/loov/schedtest").Pkg.Scope()
	init := initializer{
		laneDeclaration: scope.Lookup("Lanes"), inferLanes: scope.Lookup("InferLanes"),
		compiler: c, budget: 1 << 16,
		scenario: map[ssa.Value]bool{setup.Params[0]: true},
		start:    start, group: group, conditions: conditions,
	}
	// Analysis supplies the model's initial values. Never read a live
	// host global, even when the actor is its only user.
	for _, g := range cfg.Globals {
		t := g.Addr.Type().(*types.Pointer).Elem()
		if g.Addr.Pkg != setup.Pkg || !scalar(t) {
			continue
		}
		v, err := c.allocate(g.Addr, t, g.Addr.Name())
		if err != nil {
			return err
		}
		v.initial = normalized(g.Value)
		c.cells[g.Addr] = v
	}
	if len(setup.Params) == 2 {
		if err := init.bindInput(setup.Params[1], cfg.Invariant); err != nil {
			return err
		}
	}
	err := init.walk(setup, nil)
	c.constants = nil
	if err != nil {
		return err
	}
	if err := init.bind(); err != nil {
		return err
	}
	if err := c.planAppends(); err != nil {
		return err
	}
	if err := c.planViews(); err != nil {
		return err
	}
	// Checks observe the final bindings, including assignments after registration.
	for _, item := range c.checks {
		if err := c.checkBody(item.fn); err != nil {
			return err
		}
	}
	if len(c.entries) == 0 {
		if c.zeroInput {
			// Report invalid case storage before the missing registration.
			pos := setup.Prog.Fset.Position(setup.Pos())
			c.initCode = append(c.initCode, Fragment(`return 0,@fmt.Errorf("%%s: scenario registered no actors",%q)`, pos.String()))
			return nil
		}
		return at(setup, setup.Pos(), "missing actor")
	}
	return nil
}

func (s *initializer) instruction(ins ssa.Instruction) error {
	c, setup := s.compiler, ins.Parent()
	switch x := ins.(type) {
	case *ssa.MakeMap:
		return c.makeTable(x, false)
	case *ssa.MapUpdate:
		return s.mapUpdate(x)
	case *ssa.MakeInterface:
		if c.address(x) != nil {
			return nil
		}
	case *ssa.Send:
		if s.initialSend(x) {
			return nil
		}
	case *ssa.MakeChan:
		if s.makeChannel(x) {
			return nil
		}
	case *ssa.ChangeType:
		if ch := c.channel(x.X); ch != nil {
			c.cells[x] = &cell{typ: x.Type(), ch: ch}
			return nil
		}
	case *ssa.Alloc:
		if len(c.shared) >= 1<<16 {
			return at(setup, x.Pos(), "too many setup cells")
		}
		typ := x.Type().(*types.Pointer).Elem()
		if s.slotArray(x, typ) || c.nodeRoot(x, typ) {
			return nil
		}
		v, err := c.allocate(x, typ, x.Comment)
		if err != nil {
			return err
		}
		c.cells[x] = v
		return nil
	case *ssa.FieldAddr, *ssa.IndexAddr:
		if c.address(x.(ssa.Value)) != nil {
			return nil
		}
	case *ssa.UnOp:
		if x.Op == token.MUL && c.snapshotRecord(x) {
			return nil
		}
		if v := c.cells[x.X]; x.Op == token.MUL && v != nil && v.input != "" && scalar(x.Type()) {
			c.cells[x] = &cell{typ: x.Type(), input: v.input}
			return nil
		}
		if v := c.cells[x.X]; x.Op == token.MUL && v != nil && v.target != nil {
			c.cells[x] = v.target
			return nil
		}
	case *ssa.Slice:
		if c.view(x) {
			return nil
		}
	case *ssa.Store:
		v := c.cells[x.Addr]
		if c.tableSlot(x.Addr) {
			if v == nil || !s.initialPointer(v, s.value(x.Val)) {
				return at(setup, x.Pos(), "need an address into setup storage")
			}
			return nil
		}
		if val := c.cells[x.Val]; v != nil && isTime(v.typ) && val != nil && val.initialNow {
			v.initialNow = true
			return nil
		}
		if val := s.value(x.Val); v != nil && val != nil {
			if types.Identical(v.typ, x.Val.Type()) && c.copyInitialRecord(v, val) {
				return nil
			}
			if c.cond.locker != nil && types.Identical(v.typ, c.cond.locker) && c.isLocker(val) && v.target == nil {
				v.target = val
				return nil
			}
			if val.input != "" && types.Identical(val.typ, x.Val.Type()) && types.Identical(v.typ, x.Val.Type()) {
				v.setInput(val.input, nil)
				return nil
			}
			switch v.typ.Underlying().(type) {
			case *types.Map:
				if val.table == nil || v.target != nil {
					return at(setup, x.Pos(), "need an immutable map binding")
				}
				v.target = val
				val.label = v.label
				return nil
			case *types.Signature:
				if v.target != nil || val.body.fn == nil {
					return at(setup, x.Pos(), "need an immutable callback")
				}
				v.target = val
				return nil
			case *types.Pointer, *types.Slice, *types.Chan:
				v.target = val
				return nil
			}
		}
		init := c.known(x.Val)
		if v == nil || init == nil || !scalar(init.Type()) {
			break
		}
		v.initial, v.input = init, ""
		return nil
	case *ssa.MakeClosure:
		fn, ok := x.Fn.(*ssa.Function)
		if !ok || functionPackage(fn) != c.pkg && !c.boundTry(fn) {
			break
		}
		env := make([]*cell, len(x.Bindings))
		for i, src := range x.Bindings {
			if c.cells[src] == nil {
				return at(setup, x.Pos(), "unknown setup capture")
			}
			env[i] = c.cells[src]
		}
		c.cells[x] = &cell{typ: x.Type(), body: closure{fn, env}}
		return nil
	case *ssa.Call:
		if clockOperation(x).IsNow() {
			c.cells[x] = &cell{typ: x.Type(), initialNow: true}
			return nil
		}
		if c.readerView(x) != nil || c.initialLock(x) || c.initialAtomic(x) || c.initialGroup(x) || c.initCond(x) {
			return nil
		}
		if op, ch := c.channelBuiltin(x); ch != nil {
			switch op {
			case types.Universe.Lookup("len"):
				c.constants[x] = ssa.NewConst(constant.MakeInt64(int64(ch.initial)), x.Type())
				return nil
			case types.Universe.Lookup("cap"):
				if ch.dynamic {
					c.cells[x] = &cell{typ: x.Type(), input: ch.capacity("w.Channels")}
				} else {
					c.constants[x] = ssa.NewConst(constant.MakeInt64(int64(ch.bound)), x.Type())
				}
				return nil
			case types.Universe.Lookup("close"):
				if ch.id >= 0 && !ch.closed {
					ch.closes, ch.closed = true, true
					return nil
				}
			}
		}
		target := s.callee(x)
		args := x.Call.Args
		if target != nil {
			if ok, err := s.laneCall(x, target.Object()); ok {
				return err
			}
			_, check := s.conditions[target.Object()]
			if !check && target.Object() != s.start && target.Object() != s.group {
				return s.helper(x, target)
			}
		}
		if target == nil || len(args) < 2 || !s.scenario[args[0]] {
			break
		}
		v := s.value(args[len(args)-1])
		if v == nil || v.body.fn == nil {
			break
		}
		body := v.body
		fn := body.fn
		if kind, ok := s.conditions[target.Object()]; ok {
			return s.addCheck(x, body, kind)
		}
		label, ok := literal(c.known(args[1]))
		if !ok {
			name := s.operand(args[1])
			if c.inputType == "" || name == "" {
				return at(setup, x.Pos(), "need a constant or case actor name")
			}
			c.dynamicLabels = true
			first := len(c.entries)
			if target.Object() == s.start {
				c.initCode = append(c.initCode, fmt.Sprintf(`if name:=%s;name!=""{labels[%d]=name}`, name, first))
			} else {
				size := s.operand(args[2])
				if size == "" {
					return at(setup, x.Pos(), "need a known group size")
				}
				c.initCode = append(c.initCode, fmt.Sprintf("for i:=range min(%s,len(labels)-%d){j:=%d+i;labels[j]=%s+labels[j]}", size, first, first, name))
			}
		}
		if !c.actors[fn] {
			c.actors[fn] = true
			c.handles[fn.Params[0]] = true
			c.functions = append(c.functions, fn)
		}
		if c.groupSize != "" {
			return at(setup, x.Pos(), "case-sized group must be the last registration")
		}
		if len(c.entries) >= 4096 {
			return at(setup, x.Pos(), "too many setup actors")
		}
		if target.Object() == s.start {
			if label == "" {
				label = fmt.Sprintf("actor%d", len(c.entries))
			}
			c.entries = append(c.entries, entry{body, x, label})
		} else {
			n := c.known(args[2])
			var size int64
			if n == nil {
				// Reserve the remaining positions in the reduction mask.
				// The factory validates the size before adding the prefix.
				c.groupSize = s.operand(args[2])
				c.groupStart = len(c.entries)
				if c.inputType == "" || c.groupSize == "" || c.groupStart >= 64 || c.lanes != nil {
					return at(setup, x.Pos(), "need a bounded final group")
				}
				size = int64(64 - c.groupStart)
			} else {
				var valid bool
				size, valid = constant.Int64Val(n.Value)
				if !valid || size < 1 || size > 1024 {
					return at(setup, x.Pos(), "need 1..1024 actors per group")
				}
			}
			if int(size) > 4096-len(c.entries) {
				return at(setup, x.Pos(), "too many setup actors")
			}
			if size > 1 {
				c.groups = append(c.groups, actorGroup{len(c.entries), len(c.entries) + int(size)})
			}
			for i := range size {
				c.entries = append(c.entries, entry{body, x, fmt.Sprintf("%s[%d]", label, i)})
			}
		}
		return nil
	}
	return at(setup, ins.Pos(), fmt.Sprintf("unsupported setup instruction %T", ins))
}

func (c *compiler) storageType(v *cell) types.Type {
	if v.table != nil {
		return v.table.typ(false)
	}
	t := v.typ.Underlying()
	if isTime(v.typ) {
		return c.instantType()
	}
	if c.cond.typ != nil && types.Identical(v.typ, c.cond.typ) {
		t = types.NewArray(types.Typ[types.Bool], int64(len(c.entries)))
	} else if word := atomicScalar(v.typ); word != nil {
		t = word
	} else if c.group.typ != nil && types.Identical(v.typ, c.group.typ) {
		t = types.Typ[types.Int32]
	} else if c.isOnce(v.typ) {
		t = types.Typ[types.Uint8]
	} else if c.isRW(v.typ) {
		t = c.rwStorage(v)
	} else if c.mutex.typ != nil && types.Identical(v.typ, c.mutex.typ) {
		t = types.Typ[types.Bool]
	} else if v.array {
		t = types.NewArray(t.(*types.Array).Elem().Underlying(), int64(v.physicalLen()))
	}
	return t
}

func (c *compiler) emitWorld(actorSize int64) {
	if len(c.channels)+len(c.ops) > 0 {
		c.line("type %sChannels struct{", c.world)
		c.channelFields()
		c.line("}")
	}
	c.line("type %s struct{", c.world)
	if len(c.channels)+len(c.ops) > 0 {
		c.line("Channels %sChannels", c.world)
	}
	if c.clock {
		c.line("Now int64")
	}
	c.line("Shared struct{")
	shared := fields{}
	if len(c.timers) > 0 {
		shared["timers"] = types.NewArray(c.timerRow(), int64(len(c.entries)))
	}
	for _, table := range c.tables {
		shared[table.name] = types.NewArray(c.storageType(&cell{typ: table.typ}), int64(len(table.slots)))
	}
	for _, v := range c.shared {
		if v.indexed {
			continue
		}
		shared[v.field] = c.storageType(v)
	}
	sharedSize := c.fields(shared, wordAlign)
	c.line("}; Actors [%d]%s", len(c.entries), c.name)
	size := sharedSize + int64(len(c.entries))*actorSize
	if c.clock {
		size += 8
	}
	c.pad(size, c.copyAlign(size))
	c.line("}")
	if c.inputType == "" {
		c.line("func(w *%s) Init(){", c.world)
	} else {
		params := c.inputType
		if c.dynamicLabels {
			params += ",labels []string"
		}
		c.line("func(w *%s) Init(input %s)(int,error){", c.world, params)
	}
	if c.clock {
		c.line("w.Now=1")
	}
	for i, t := range c.initVars {
		c.line("var u%d %s; _=u%d", i, t.Underlying(), i)
	}
	for _, stmt := range c.initCode {
		c.line("%s", stmt)
	}
	if len(c.entries) == 0 {
		c.line("}")
		return
	}
	c.setupChannels()
	var assign func(*cell)
	assign = func(v *cell) {
		if v.array {
			for _, child := range v.members {
				if child != nil {
					assign(child)
				}
			}
			return
		}
		if v.initialNow {
			c.line("w.Shared.%s=%s", v.field, c.now())
		} else if c.isRW(v.typ) && v.initial != nil {
			c.line("w.Shared.%s.Count=%s", v.field, c.expr(v.initial))
		} else if v.input != "" {
			c.line("w.Shared.%s=%s", v.field, v.input)
		} else if v.initial != nil {
			c.line("w.Shared.%s=%s", v.field, c.expr(v.initial))
		}
	}
	for _, v := range c.shared {
		assign(v)
	}
	if c.groupSize != "" {
		c.line("return %s,nil", c.groupSize)
	} else if c.inputType != "" {
		c.line("return len(w.Actors),nil")
	}
	c.line("}")
}

func (c *compiler) allowRecord(t types.Type) bool {
	n, ok := types.Unalias(t).(*types.Named)
	return !ok || c.allow != nil && c.allow(n)
}

// A captured record has one storage location for each leaf. Repeated
// field selections, including those through a receiver, resolve to the
// same cell. A whole-record operation still needs separate validation.
func (c *compiler) allocate(x ssa.Value, t types.Type, label string) (*cell, error) {
	v := &cell{typ: t, label: label}
	switch {
	case c.cond.locker != nil && types.Identical(t, c.cond.locker):
		return v, nil
	case c.cond.typ != nil && types.Identical(t, c.cond.typ):
		return c.newCond(label), nil
	case c.isOnce(t), c.isRW(t), registerType(t), atomicScalar(t) != nil,
		c.group.typ != nil && types.Identical(t,
			c.group.typ),
		c.mutex.typ != nil && types.Identical(t,
			c.mutex.typ):
		v.field = fmt.Sprintf("X%d", len(c.shared))
		c.shared = append(c.shared, v)
	default:
		switch t.Underlying().(type) {
		case *types.Chan:
			elem := t.Underlying().(*types.Chan).Elem()
			if !wordScalar(elem) && !signal(elem) {
				return nil, at(x.Parent(), x.Pos(), "need a scalar or signal channel")
			}
			v.target = &cell{typ: t, ch: &channel{id: -1, elem: elem}}
			return v, nil
		case *types.Map, *types.Pointer, *types.Slice, *types.Signature:
			return v, nil
		}
		if array, ok := t.Underlying().(*types.Array); ok && array.Len() <= 64 {
			if record, ok := array.Elem().Underlying().(*types.Struct); ok {
				return c.recordArray(x, v, array, record)
			}
		}
		if array, ok := t.Underlying().(*types.Array); ok && (array.Len() <= 65536 && scalar(array.Elem()) || arrayElements(array, 64) > 0) {
			c.elements += max(array.Len(), arrayElements(array, 64))
			if c.elements > 1<<20 {
				return nil, at(x.Parent(), x.Pos(), "too many setup array elements")
			}
			v.initArray(array.Len())
			v.field = fmt.Sprintf("X%d", len(c.shared))
			c.shared = append(c.shared, v)
			if array.Len() <= 64 {
				for i := range v.members {
					v.member(i)
				}
			}
			return v, nil
		}
		record, ok := t.Underlying().(*types.Struct)
		if !ok {
			return nil, at(x.Parent(), x.Pos(), fmt.Sprintf("unsupported setup storage %s", t))
		}
		if !c.allowRecord(t) {
			return nil, at(x.Parent(), x.Pos(), "need a record without type contracts")
		}
		for f := range record.Fields() {
			child, err := c.allocate(x, f.Type(), label+"."+f.Name())
			if err != nil {
				return nil, err
			}
			v.members = append(v.members, child)
		}
	}
	return v, nil
}

func (c *compiler) address(addr ssa.Value) *cell {
	if v := c.cells[addr]; v != nil {
		return v
	}
	var parent ssa.Value
	var index int64
	switch x := addr.(type) {
	case *ssa.Call:
		return c.readerView(x)
	case *ssa.MakeInterface:
		if c.cond.locker != nil && types.Identical(x.Type(), c.cond.locker) {
			if mu := c.address(x.X); c.isLocker(mu) {
				c.cells[x] = mu
				return mu
			}
		}
		return nil
	case *ssa.UnOp:
		if x.Op == token.MUL {
			if ptr := c.address(x.X); ptr != nil {
				return ptr.target
			}
		}
		return nil
	case *ssa.FieldAddr:
		parent, index = x.X, int64(x.Field)
	case *ssa.IndexAddr:
		n := c.known(x.Index)
		if n == nil {
			return nil
		}
		i, ok := constant.Int64Val(n.Value)
		if !ok {
			return nil
		}
		parent, index = x.X, i
	default:
		return nil
	}
	base := c.address(parent)
	if base != nil && index >= int64(len(base.members)) {
		if x, ok := addr.(*ssa.IndexAddr); ok && c.guardedIndex(x, base, int(index)) {
			v := base.member(int(index))
			c.cells[addr] = v
			return v
		}
	}
	if base == nil || index < 0 || index >= int64(len(base.members)) {
		return nil
	}
	v := base.member(int(index))
	c.cells[addr] = v
	return v
}

// A closure over fixed cells is a direct call with implicit addresses.
// All invocations of its body must agree on those addresses.
func (c *compiler) bindClosure(x *ssa.MakeClosure) error {
	fn, ok := x.Fn.(*ssa.Function)
	if !ok || functionPackage(fn) != c.pkg {
		return at(x.Parent(), x.Pos(), "need a local closure")
	}
	for i, src := range x.Bindings {
		dst := fn.FreeVars[i]
		v := c.cells[src]
		if v == nil || v.length != nil || c.vars[src] != "" || (c.cells[dst] != nil && c.cells[dst] != v) {
			return at(x.Parent(), x.Pos(), "need a stable captured cell")
		}
		if c.refs.slots[src] {
			for _, use := range *dst.Referrers() {
				switch use.(type) {
				case *ssa.DebugRef, *ssa.UnOp, *ssa.MakeClosure:
				default:
					return at(fn, use.Pos(), "need a read-only captured pointer")
				}
			}
			c.refs.slots[dst] = true
		}
		c.cells[dst] = v
	}
	return nil
}
