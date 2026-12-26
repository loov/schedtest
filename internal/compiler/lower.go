package compiler

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"slices"
	"strconv"
)

// instruction has one successor or two for a branch. A negative successor ends
// the actor. Helpers expand at each call site so the PC identifies the whole
// caller chain.
type instruction struct {
	ready                  string
	invoke                 *invocation
	bounds                 *operand
	cases                  []communication
	appendValue            bool
	site                   string
	sync                   syncKind
	live                   map[string]bool
	defs                   []string
	write                  string
	target, rhs, condition *operand
	op                     token.Token
	receiver               string
	panics                 bool
	reads                  []string
	stmt, test             string
	label                  string
	variants               int
	next, other            int
}

// variable pairs a generated field name with the Go spelling of its type.
type variable struct{ name, typ string }

// program holds the control flow and storage bindings for one actor and its
// inlined helpers.
type program struct {
	queued      bool
	extended    bool
	refs        map[types.Object]*operand
	frame       map[string]bool
	indices     map[string]int // array field to journal index for tracked writes
	allocations []allocation
	*source
	name, world           string
	worldObj              *types.TypeName // nil for a generated scenario world
	member                string          // entry label of a group member as an expression of its actor id
	fields, locals, temps []variable
	names                 map[types.Object]string
	active                map[*ast.FuncDecl]bool
	code                  []instruction
	controlled            bool
	entry                 int
	lockers               map[string]locker // by condition field
	onces                 map[string]onceFunc
	onceResults           []*operand // where a return stores while lowering a OnceValue body
	onceMethod            *ast.FuncDecl
	inOnce                bool           // while lowering a OnceFunc body
	exitUnlock            *ast.DeferStmt // lowered as a step at the end of the actor
}

// scalar recognizes the built-in int, bool and string types.
func scalar(t types.Type) bool {
	return t == types.Typ[types.Int] || t == types.Typ[types.Bool] || t == types.Typ[types.String]
}

// lower expands an actor and its helpers into a checked instruction graph.
func (s *source) lower(root *ast.FuncDecl) *program {
	p := &program{source: s, name: lowerFirst(root.Name.Name), names: make(map[types.Object]string), active: make(map[*ast.FuncDecl]bool)}
	p.entry = p.function(root, -1)
	p.validate(root)
	return p
}

// validate checks that an actor starts at a gate and reaches one on every loop
// iteration. It then runs liveness, which assigns frame storage and renders
// every instruction, so call it once after the actor is fully lowered.
func (p *program) validate(root ast.Node) {
	if p.entry < 0 {
		p.fail(root, "empty actor")
	}
	first := p.code[p.entry]
	if first.variants == 0 && first.sync != lockMutex {
		p.fail(root, "actor must begin with Step, Choose or Lock")
	}
	p.checkCycles(root)
	p.liveness()
}

// function expands one call site, routing returns to exit, and returns its
// entry PC.
func (p *program) function(fn *ast.FuncDecl, exit int) int {
	if p.active[fn] {
		p.fail(fn, "recursive calls are unsupported")
	}
	p.active[fn] = true
	defer delete(p.active, fn)
	p.defined(fn)
	p.useCode(fn)
	// Only the method bound to a OnceValue field stores its results.
	results := 0
	if fn == p.onceMethod {
		results = len(p.onceResults)
	} else if p.onceResults != nil {
		saved := p.onceResults
		p.onceResults = nil
		defer func() { p.onceResults = saved }()
	}
	sig := p.info.Defs[fn.Name].Type().(*types.Signature)
	args := sig.Params()
	var world *types.Var
	switch {
	case sig.Recv() != nil && args.Len() <= 1:
		world = sig.Recv()
	case sig.Recv() == nil && args.Len() == 2:
		world = args.At(1)
	default:
		p.fail(fn, "expected func(*schedtest.Actor, *World) or a method on *World")
	}
	if sig.Results().Len() != results || args.Len() > 0 && !schedtestPointer(args.At(0).Type(), "Actor") {
		p.fail(fn, "expected an actor and no return values")
	}
	ptr, ok := types.Unalias(world.Type()).(*types.Pointer)
	if !ok {
		p.fail(fn, "expected a pointer to shared state")
	}
	named, ok := types.Unalias(ptr.Elem()).(*types.Named)
	if !ok || named.TypeArgs().Len() != 0 {
		p.fail(fn, "expected a named, non-generic state struct")
	}
	if named.Obj().Pkg() != p.pkg {
		p.fail(fn, "expected a local state struct")
	}
	if p.world == "" {
		p.worldObj = named.Obj()
		p.world = p.worldObj.Name()
		st, ok := named.Underlying().(*types.Struct)
		if !ok {
			p.fail(fn, "expected a shared struct")
		}
		p.useType(named)
		locks, conds := 0, 0
		var mutex string
		p.onces = p.bindOnces(st)
		for f := range st.Fields() {
			if f.Embedded() || f.Name() == "_" {
				p.fail(fn, "unsupported embedded or blank field")
			}
			p.useType(f.Type())
			// Generated code names the synchronization types directly, so
			// see through aliases such as type Mutex = sync.Mutex.
			t := types.Unalias(f.Type())
			typ := syncType(t)
			switch typ {
			case "sync.Mutex":
				locks++
				mutex = f.Name()
			case "sync.Cond":
				conds++
			default:
				if p.onces[f.Name()].fn != nil {
					p.extended = true
					p.fields = append(p.fields, variable{f.Name(), p.onceType(f)})
					continue
				}
				if primitiveType[typ] != "" {
					p.extended = true
					p.fields = append(p.fields, variable{f.Name(), typ})
					continue
				}
				if !sharedType(t) {
					p.fail(fn, "unsupported shared field "+f.Name())
				}
				typ = p.valueName(t)
			}
			p.fields = append(p.fields, variable{f.Name(), typ})
		}
		if conds > 0 {
			if locks != 1 {
				mutex = ""
			}
			p.lockers = p.bindConds(fn, st, mutex)
		}
		p.controlled = locks > 0 || p.extended
	} else if named.Obj() != p.worldObj {
		p.fail(fn, "helpers must share the actor's world")
	}
	if args.Len() > 0 {
		p.names[args.At(0)] = "a"
	}
	p.names[world] = "w"
	p.private(fn.Body)
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		if d, ok := n.(*ast.DeferStmt); ok {
			if len(fn.Body.List) < 2 || fn.Body.List[1] != d {
				p.fail(d, "deferred unlock must immediately follow the initial lock")
			}
			first, ok := fn.Body.List[0].(*ast.ExprStmt)
			if !ok {
				p.fail(d, "expected an initial lock")
			}
			call, ok := first.X.(*ast.CallExpr)
			if !ok {
				p.fail(d, "expected an initial lock")
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "Lock" && sel.Sel.Name != "RLock" {
				p.fail(d, "expected an initial lock")
			}
			unlock, ok := d.Call.Fun.(*ast.SelectorExpr)
			release := map[string]string{"Lock": "Unlock", "RLock": "RUnlock"}[sel.Sel.Name]
			if !ok || unlock.Sel.Name != release || !p.sameVar(unlock.X, sel.X) {
				p.fail(d, "deferred unlock must release the initial lock")
			}
		}
		return true
	})
	if p.triesLock && len(p.active) == 1 && len(fn.Body.List) > 1 {
		if d, ok := fn.Body.List[1].(*ast.DeferStmt); ok {
			if unlock, ok := p.primitive(d.Call, nil, exit); ok {
				// Every return goes through the unlock. The lock is the
				// first statement, so the actor holds it at each one.
				p.exitUnlock = d
				exit = unlock
			}
		}
	}
	return p.block(fn.Body, exit, exit)
}

// emit appends an instruction and returns its index for use by predecessors.
func (p *program) emit(i instruction) int {
	p.code = append(p.code, i)
	return len(p.code) - 1
}

// block lowers a block backward so each statement knows its successor.
func (p *program) block(b *ast.BlockStmt, next, exit int) int {
	for _, v := range slices.Backward(b.List) {
		next = p.lowerStmt(v, next, exit)
	}
	return next
}

// identity resolves a parameter name through the active helper bindings.
func (p *program) identity(x ast.Expr) string {
	id, ok := ast.Unparen(x).(*ast.Ident)
	if !ok {
		return ""
	}
	return p.names[p.info.ObjectOf(id)]
}

// gate recognizes a scheduling call on the actor parameter and records its
// choices.
func (p *program) gate(call *ast.CallExpr, method string, next int) (instruction, bool) {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != method || p.identity(sel.X) != "a" {
		return instruction{}, false
	}
	label, ok := call.Args[0].(*ast.BasicLit)
	if !ok {
		p.fail(call, "expected a literal step label")
	}
	i := instruction{site: p.position(call), label: label.Value, variants: 1, next: next}
	if method == "Choose" {
		v, ok := call.Args[1].(*ast.BasicLit)
		if !ok || v.Kind != token.INT {
			p.fail(call, "expected an integer literal")
		}
		count, exact := constant.Int64Val(p.info.Types[v].Value)
		if !exact || count < 1 || int64(int(count)) != count {
			p.fail(v, "expected positive variant count")
		}
		i.variants = int(count)
	}
	return i, true
}

// lowerStmt connects one statement to its fallthrough and return targets.
func (p *program) lowerStmt(st ast.Stmt, next, exit int) int {
	if p.channels() {
		if g, ok := p.channelGate(st, next, exit); ok {
			return p.emit(g)
		}
	}
	i := instruction{site: p.position(st), next: next}
	switch x := st.(type) {
	case *ast.ReturnStmt:
		if len(x.Results) > 0 {
			if len(p.onceResults) != len(x.Results) {
				p.fail(x, "return each OnceValues result as its own expression")
			}
			for k := len(x.Results) - 1; k >= 0; k-- {
				exit = p.emit(instruction{site: i.site, target: p.onceResults[k], op: token.ASSIGN, rhs: p.expr(x.Results[k]), next: exit})
			}
		}
		return exit
	case *ast.BlockStmt:
		return p.block(x, next, exit)
	case *ast.AssignStmt:
		if len(x.Rhs) == 1 {
			if c, ok := ast.Unparen(x.Rhs[0]).(*ast.CallExpr); ok {
				if step, ok := p.primitive(c, x.Lhs, next); ok {
					if p.code[step].invoke != nil {
						p.code[step].invoke.op = x.Tok
					}
					return step
				}
				if inv := p.invocation(c, x.Lhs); inv != nil {
					i.invoke = inv
					inv.op = x.Tok
					return p.emit(i)
				}
				if step, ok := p.onceCall(c, x.Lhs, x.Tok, next); ok {
					return step
				}
			}
			if ref := p.ref(x.Lhs[0]); ref != nil {
				if x.Tok != token.DEFINE {
					p.fail(st, "cannot reassign an indexed pointer")
				}
				i.target = ref.y
				i.op = token.ASSIGN
				i.rhs = p.expr(ast.Unparen(ast.Unparen(x.Rhs[0]).(*ast.UnaryExpr).X).(*ast.IndexExpr).Index)
				i.bounds = ref
				return p.emit(i)
			}
		}
		if len(x.Lhs) != 1 {
			p.fail(st, "use single assignments")
		}
		i.op = x.Tok
		if i.op == token.DEFINE {
			i.op = token.ASSIGN
		}
		if _, ok := p.typeOf(x.Lhs[0]).Underlying().(*types.Chan); ok {
			p.fail(x, "channel reassignment is unsupported")
		}
		if _, ok := p.typeOf(x.Lhs[0]).Underlying().(*types.Slice); ok {
			call, ok := x.Rhs[0].(*ast.CallExpr)
			if !ok || !p.builtin(call, "append") || len(call.Args) != 2 || call.Ellipsis.IsValid() || p.identity(x.Lhs[0]) == "" || p.identity(x.Lhs[0]) != p.identity(call.Args[0]) {
				p.fail(x, "only append one value to the same bounded slice")
			}
			i.target = p.expr(x.Lhs[0])
			i.appendValue = true
			i.rhs = p.expr(call.Args[1])
			return p.emit(i)
		}
		i.target = p.expr(x.Lhs[0])
		if call, ok := x.Rhs[0].(*ast.CallExpr); ok {
			if g, ok := p.gate(call, "Choose", next); ok {
				if i.target.x != nil || i.op != token.ASSIGN {
					p.fail(x, "assign Choose to a temporary before indexed or compound assignment")
				}
				g.target, g.op = i.target, i.op
				g.rhs = &operand{typ: types.Typ[types.Int], name: "variant"}
				return p.emit(g)
			}
		}
		i.rhs = p.expr(x.Rhs[0])
	case *ast.IncDecStmt:
		i.target = p.expr(x.X)
		i.op = x.Tok
	case *ast.IfStmt:
		if x.Init != nil {
			p.fail(st, "if initializer unsupported")
		}
		if neg, ok := x.Cond.(*ast.UnaryExpr); ok && neg.Op == token.NOT && x.Else == nil && len(x.Body.List) == 1 {
			if call, ok := neg.X.(*ast.CallExpr); ok {
				if _, ok := x.Body.List[0].(*ast.ReturnStmt); ok {
					if g, ok := p.gate(call, "Step", next); ok {
						return p.emit(g)
					}
				}
			}
		}
		i.condition = p.expr(x.Cond)
		i.next = p.block(x.Body, next, exit)
		i.other = next
		if x.Else != nil {
			i.other = p.lowerStmt(x.Else, next, exit)
		}
	case *ast.ForStmt:
		if x.Init != nil || x.Post != nil || x.Cond == nil {
			p.fail(st, "expected for condition { ... }")
		}
		i.condition = p.expr(x.Cond)
		i.other = next
		index := p.emit(i)
		body := p.block(x.Body, index, exit)
		p.code[index].next = body
		return index
	case *ast.ExprStmt:
		call, ok := ast.Unparen(x.X).(*ast.CallExpr)
		if !ok {
			p.fail(st, "expected an actor helper or synchronization call")
		}
		if p.builtin(call, "panic") {
			msg, ok := ast.Unparen(call.Args[0]).(*ast.BasicLit)
			if !ok || msg.Kind != token.STRING {
				p.fail(call, "expected a string literal in panic")
			}
			i.stmt, i.panics, i.next = "panic("+msg.Value+")", true, -1
			return p.emit(i)
		}
		if g, ok := p.gate(call, "Step", next); ok {
			return p.emit(g)
		}
		if g, ok := p.gate(call, "Choose", next); ok {
			return p.emit(g)
		}
		if step, ok := p.primitive(call, nil, next); ok {
			return step
		}
		if step, ok := p.onceCall(call, nil, token.ASSIGN, next); ok {
			return step
		}
		if inv := p.invocation(call, nil); inv != nil {
			i.invoke = inv
			return p.emit(i)
		}
		if id, ok := call.Fun.(*ast.Ident); ok {
			fn, _ := p.info.Uses[id].(*types.Func)
			if helper := p.functions[fn]; helper != nil && len(call.Args) == 2 && p.identity(call.Args[0]) == "a" && p.identity(call.Args[1]) == "w" {
				return p.function(helper, next)
			}
		}
		if sel, ok := call.Fun.(*ast.SelectorExpr); ok && p.identity(sel.X) == "w" {
			fn, _ := p.info.Uses[sel.Sel].(*types.Func)
			if helper := p.functions[fn]; helper != nil && (len(call.Args) == 0 || len(call.Args) == 1 && p.identity(call.Args[0]) == "a") {
				return p.function(helper, next)
			}
		}
		i.stmt, i.sync = p.syncCall(call)
		i.receiver = ast.Unparen(call.Fun.(*ast.SelectorExpr).X).(*ast.SelectorExpr).Sel.Name
		if i.sync == waitCond {
			// RWMutex.Lock announces the writer before it competes, so a
			// notified waiter first requests the lock, then takes it.
			l := p.lockers[i.receiver]
			if l.rw && !l.read {
				name := "w." + l.field
				i.next = p.emit(instruction{site: i.site, label: strconv.Quote(l.field + ".Lock"), ready: name + ".CanWrite()", stmt: name + ".AcquireWrite()", variants: 1, next: next})
			}
			if l.rw && p.triesLock {
				// The wait releases the lock, so it needs the same step
				// before it as an Unlock, see primitive.
				method := ".Unlock"
				if l.read {
					method = ".RUnlock"
				}
				return p.emit(instruction{site: i.site, label: strconv.Quote(l.field + method), variants: 1, next: p.emit(i)})
			}
		}
	case *ast.DeferStmt:
		if x == p.exitUnlock {
			return next
		}
		if len(p.active) > 1 || len(x.Call.Args) != 0 {
			p.fail(st, "only actor-level deferred unlocks are supported")
		}
		sel, ok := x.Call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "Unlock" && sel.Sel.Name != "RUnlock" {
			p.fail(st, "expected deferred unlock")
		}
		unlock, _ := p.syncCall(x.Call)
		i.stmt = "defer " + unlock
		i.sync = deferUnlock
		i.receiver = ast.Unparen(sel.X).(*ast.SelectorExpr).Sel.Name
	default:
		p.fail(st, "unsupported actor statement")
	}
	return p.emit(i)
}

// syncCall recognizes a no-argument synchronization call on a world field.
func (p *program) syncCall(call *ast.CallExpr) (string, syncKind) {
	if sel, ok := call.Fun.(*ast.SelectorExpr); ok && len(call.Args) == 0 {
		if receiver, ok := ast.Unparen(sel.X).(*ast.SelectorExpr); ok && p.identity(receiver.X) == "w" {
			method := sel.Sel.Name
			prefix := "w." + receiver.Sel.Name + "." + method
			// Match the receiver type too: a user type can have an Unlock method.
			switch syncType(p.typeOf(receiver)) + "." + method {
			case "sync.Mutex.Lock":
				return prefix + "(a)", lockMutex
			case "sync.Cond.Wait":
				return prefix + "(a)", waitCond
			case "sync.Cond.Signal":
				return prefix + "(a)", signalCond
			case "sync.Mutex.Unlock", "sync.RWMutex.Unlock", "sync.RWMutex.RUnlock":
				return prefix + "()", unlockLock
			case "sync.Cond.Broadcast":
				return prefix + "()", broadcastCond
			}
		}
	}
	p.fail(call, "unsupported call")
	return "", notSync
}

// checkCycles rejects paths that can loop without yielding and keep
// synctest.Wait from returning.
func (p *program) checkCycles(root ast.Node) {
	seen := make([]byte, len(p.code))
	var visit func(int)
	visit = func(pc int) {
		if pc < 0 || seen[pc] == 2 {
			return
		}
		if seen[pc] == 1 {
			p.fail(root, "loop must cross a scheduling point on every iteration")
		}
		seen[pc] = 1
		i := p.code[pc]
		if i.variants == 0 && i.sync != lockMutex && i.sync != waitCond {
			visit(i.next)
			if i.condition != nil {
				visit(i.other)
			}
		}
		seen[pc] = 2
	}
	for pc := range p.code {
		visit(pc)
	}
}

// private uses object identity to give shadowed locals distinct names.
func (p *program) private(body *ast.BlockStmt) {
	if p.refs == nil {
		p.refs = map[types.Object]*operand{}
	}
	ast.Inspect(body, func(n ast.Node) bool {
		if a, ok := n.(*ast.AssignStmt); ok {
			p.indexedRef(a)
		}
		if id, ok := n.(*ast.Ident); ok {
			if obj, ok := p.info.Defs[id].(*types.Var); ok {
				if p.refs[obj] != nil {
					return true
				}
				if !basicValue(obj.Type()) || id.Name == "_" {
					p.fail(id, "expected a private int, bool or string")
				}
				v := variable{fmt.Sprintf("V%d_%s", len(p.locals), id.Name), p.valueName(obj.Type())}
				p.locals = append(p.locals, v)
				p.names[obj] = "f." + v.name
			}
		}
		return true
	})
}
