package compiler

import (
	"fmt"
	"go/constant"
	"go/token"
	"go/types"
	"slices"
	"strconv"

	"golang.org/x/tools/go/ssa"
)

type recovery struct {
	d       *ssa.Defer
	dest    ssa.Value
	assign  bool
	landing int
	payload bool
	missing *ssa.Panic
}

func (c *compiler) discardsRecovery(body *ssa.Function) bool {
	call := soleCall(body)
	if call == nil {
		return false
	}
	if _, controlled := c.controls[call]; controlled {
		return false
	}
	b, ok := call.Call.Value.(*ssa.Builtin)
	return ok && b.Object() == types.Universe.Lookup("recover")
}

// A successful recovery replaces the pending exit. Earlier defers may
// still pause or raise a new panic before the implicit return.
func (c *compiler) planRecovery(d *ssa.Defer) bool {
	fn := d.Parent()
	if !c.actors[fn] && d.Block() != fn.Blocks[0] || len(d.Call.Args) != 0 || c.recoveries[fn].d != nil {
		return false
	}
	r := recovery{d: d}
	if lit, ok := d.Call.Value.(*ssa.MakeClosure); ok {
		if !onlyDefer(lit, d) || c.intrinsic != nil && c.intrinsic(d.Call.StaticCallee()) {
			return false
		}
		if assign, ok := recoverBool(lit); ok {
			r.assign = assign
		} else if storesRecovery(lit) {
			r.payload, r.assign = true, true
			c.recoverValues = true
		} else {
			return false
		}
		r.dest = lit.Bindings[0]
	} else {
		body := c.closedFunction(&d.Call)
		if body == nil {
			return false
		}
		if site, test := deferredPanic(body); site != nil && test == token.EQL {
			if !c.panicBox(site.X.(*ssa.MakeInterface)) {
				return false
			}
			r.missing = site
		} else if c.actors[fn] || !c.discardsRecovery(body) {
			// A bare recover in an actor is an ordinary deferred call.
			// Reserve the recovery record for a defer that uses the value.
			return false
		}
	}
	// Unwinding discards ordinary registers. Only the captured result
	// cell remains available to the implicit return.
	for _, ins := range c.code(fn.Recover) {
		switch x := ins.(type) {
		case *ssa.DebugRef, *ssa.Return:
		case *ssa.UnOp:
			if x.Op != token.MUL || x.X != r.dest {
				return false
			}
		default:
			return false
		}
	}
	if c.memory && r.dest != nil {
		c.deferOffer(d, "write")
	}
	if c.recoveries == nil {
		c.recoveries = map[*ssa.Function]recovery{}
	}
	if !c.actors[fn] {
		r.landing = c.newPC()
	}
	c.recoveries[fn] = r
	return true
}

func (c *compiler) skipRecovery(b *ssa.BasicBlock) bool {
	return b == b.Parent().Recover && len(b.Preds) == 0 && c.recoveries[b.Parent()].landing == 0
}

func (c *compiler) emitRecovery(r recovery) {
	c.line("panicking:=s.panicking(exit)")
	if r.missing != nil {
		// The defer consumes a panic, or raises its own on normal return.
		// The replacement must continue unwinding into the caller.
		c.line("if !panicking && exit<=%d{exit=%d}", c.lastPC+1, c.faultPC(c.panicFault(r.missing)))
	}
	if !r.assign {
		c.line("if panicking{")
	}
	if r.dest != nil {
		if c.pc[r.d] != 0 {
			c.parkDefer(r.d)
			if len(c.gaps) > 0 {
				c.line("*acted=true")
			}
		}
		value := "panicking"
		if r.payload {
			value = "s.recovered(exit)"
		}
		c.line("%s=%s", c.cells[r.dest].reference(), value)
	}
	if r.assign {
		c.line("if panicking{")
	}
	if r.landing == 0 {
		c.line("exit=%d}", c.lastPC+1)
		return
	}
	c.line("exit=%d;s.pc=0", r.landing)
	if c.levels == nil {
		c.line("clear(s.callers[depth:]);s.depth=%s(depth)", word(c.depth).String())
	}
	if c.textPayload {
		c.line(`s.text=""`)
	}
	if c.payload {
		c.line("s.payload=0")
	}
	c.line("}")
}

// A recovered panic returns to the caller in the same scheduler step,
// even when a deferred call parked while unwinding.
func (c *compiler) resumeRecovery() {
	for _, d := range c.deferred {
		r := c.recoveries[d.Parent()]
		if r.d != d || r.landing == 0 {
			continue
		}
		c.line("if s.pc==%d{s.pc=0", r.landing)
		if c.levels == nil {
			c.line("depth=s.depth")
		}
		c.line("goto block%d}", c.blocks[d.Parent().Recover])
	}
}

// Keep only the observable parts of an interface in a snapshot.
// Zero is nil. Runtime errors support only nil and type tests. Scalar
// values also carry their exact Go type, including named types.
var boxType = types.NewStruct([]*types.Var{
	types.NewField(token.NoPos, nil, "Kind", types.Typ[types.Int], false),
	types.NewField(token.NoPos, nil, "Word", types.Typ[types.Uint64], false),
	types.NewField(token.NoPos, nil, "Text", types.Typ[types.String], false),
}, nil)

func (c *compiler) typeID(t types.Type) int {
	for i, typ := range c.boxTypes {
		if types.Identical(t, typ) {
			return i + 2
		}
	}
	c.boxTypes = append(c.boxTypes, t)
	return len(c.boxTypes) + 1
}

func (c *compiler) boxed(v ssa.Value) string {
	field, value := "Word", "s.payload"
	if textType(v.Type()) {
		field, value = "Text", "s.text"
	}
	if k, ok := v.(*ssa.Const); ok {
		k = normalized(k)
		switch k.Value.Kind() {
		case constant.String:
			value = k.Value.ExactString()
		case constant.Bool:
			value = "0"
			if constant.BoolVal(k.Value) {
				value = "1"
			}
		case constant.Int:
			n, ok := constant.Uint64Val(k.Value)
			if !ok {
				i, _ := constant.Int64Val(k.Value)
				n = uint64(i)
			}
			value = strconv.FormatUint(n, 10)
		}
	}
	return fmt.Sprintf("%s{Kind:%d,%s:%s}", boxType, c.typeID(v.Type()), field, value)
}

func (c *compiler) emitRecovered() {
	if !c.recoverValues {
		return
	}
	c.line("func(s *%s) recovered(exit %sPC) %s {switch exit{", c.name, c.name, boxType)
	for i, f := range c.faults {
		if f.panicType == "" {
			continue
		}
		if f.raised != nil {
			c.line("case %d:return %s", c.lastPC+3+i, c.boxed(f.raised))
		} else {
			c.line("case %d:return %s{Kind:1}", c.lastPC+3+i, boxType)
		}
	}
	c.line("};return %s{}}", boxType)
}

func (c *compiler) box(v ssa.Value) {
	if c.boxes == nil {
		c.boxes = map[ssa.Value]bool{}
	}
	c.boxes[v] = true
	c.variable(v)
}

func emptyInterface(t types.Type) bool {
	it, ok := t.Underlying().(*types.Interface)
	return ok && it.Empty()
}

// No arbitrary interfaces enter the comparable state. The compiler
// creates boxes only for basic comparisons and proven recoveries.
func literalComparison(x *ssa.BinOp) bool {
	_, left := x.X.(*ssa.MakeInterface)
	_, right := x.Y.(*ssa.MakeInterface)
	return left || right || x.X == x.Y
}

func comparisonBox(x *ssa.MakeInterface) bool {
	if _, ok := x.X.(*ssa.Const); !ok || !emptyInterface(x.Type()) || !scalar(x.X.Type()) {
		return false
	}
	for _, ins := range *x.Referrers() {
		switch use := ins.(type) {
		case *ssa.DebugRef:
		case *ssa.BinOp:
			if use.Op != token.EQL && use.Op != token.NEQ {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func (c *compiler) canUnbox(x *ssa.TypeAssert) bool {
	if !x.CommaOk || !c.boxes[x.X] {
		return false
	}
	if scalar(x.AssertedType) {
		return true
	}
	// Runtime errors never escape as Go interface values.
	if !runtimeAssertion(x) {
		return false
	}
	for _, v := range results(x) {
		if projection := v.(*ssa.Extract); projection.Index == 0 {
			for _, use := range *projection.Referrers() {
				if _, debug := use.(*ssa.DebugRef); !debug {
					return false
				}
			}
			c.omit[projection] = true
		}
	}
	return true
}

func (c *compiler) unbox(x *ssa.TypeAssert) {
	value, ok := "_", "_"
	for _, v := range results(x) {
		if v.(*ssa.Extract).Index == 0 {
			value = c.vars[v]
		} else {
			ok = c.vars[v]
		}
	}
	src := c.expr(x.X)
	if !scalar(x.AssertedType) {
		c.line("%s=%s.Kind==1", ok, src)
		return
	}
	typ := x.AssertedType.Underlying()
	expr := fmt.Sprintf("%s(%s.Word)", typ, src)
	if textType(typ) {
		expr = src + ".Text"
	} else if typ == types.Typ[types.Bool] {
		expr = src + ".Word!=0"
	}
	c.line("%s,%s=%s,false", value, ok, zeroValue(typ))
	c.line("if %s.Kind==%d{%s,%s=%s,true}", src, c.typeID(x.AssertedType), value, ok, expr)
}

// storesRecovery recognizes a deferred closure whose only effect is
// to store the result of recover into its captured interface.
func storesRecovery(c *ssa.MakeClosure) bool {
	fn := c.Fn.(*ssa.Function)
	if len(fn.Blocks) != 1 || len(c.Bindings) != 1 || fn.Signature.Results().Len() != 0 {
		return false
	}
	code := recoveryBody(fn.Blocks[0])
	if len(code) != 3 {
		return false
	}
	call, ok := code[0].(*ssa.Call)
	if !ok || !callsRecover(call) {
		return false
	}
	store, ok := code[1].(*ssa.Store)
	_, ret := code[2].(*ssa.Return)
	return ok && ret && store.Addr == fn.FreeVars[0] && store.Val == call
}

// The supported scalar payloads have no methods. All supported runtime
// faults implement both error and runtime.Error, including panic(nil).
// runtimeAssertion reports whether a recovery tests for error or runtime.Error.
func runtimeAssertion(x *ssa.TypeAssert) bool {
	if types.Identical(x.AssertedType, types.Universe.Lookup("error").Type()) {
		return true
	}
	if pkg := x.Parent().Prog.ImportedPackage("runtime"); pkg != nil {
		obj := pkg.Pkg.Scope().Lookup("Error")
		return obj != nil && types.Identical(x.AssertedType, obj.Type())
	}
	return false
}

// recoverBool matches a direct recover that writes a captured boolean.
// The first result says whether a normal return also writes false.
func recoverBool(c *ssa.MakeClosure) (assign, ok bool) {
	if len(c.Bindings) != 1 {
		return false, false
	}
	fn := c.Fn.(*ssa.Function)
	if len(fn.Blocks) != 1 && len(fn.Blocks) != 3 {
		return false, false
	}
	start := fn.Blocks[0]
	code := recoveryBody(start)
	if len(code) < 3 {
		return false, false
	}
	call, ok := code[0].(*ssa.Call)
	if !ok || !callsRecover(call) {
		return false, false
	}
	cmp, ok := code[1].(*ssa.BinOp)
	if !ok || cmp.Op != token.NEQ || cmp.X != call {
		return false, false
	}
	nilValue, ok := cmp.Y.(*ssa.Const)
	if !ok || !nilValue.IsNil() {
		return false, false
	}
	if len(code) == 4 && len(fn.Blocks) == 1 {
		store, ok := code[2].(*ssa.Store)
		ret, returns := code[3].(*ssa.Return)
		if ok && store.Addr == fn.FreeVars[0] && store.Val == cmp && returns && len(ret.Results) == 0 {
			return true, true
		}
		return false, false
	}
	branch, ok := code[2].(*ssa.If)
	if !ok || len(code) != 3 || branch.Cond != cmp || len(start.Succs) != 2 {
		return false, false
	}
	then, done := start.Succs[0], start.Succs[1]
	if len(then.Succs) != 1 || then.Succs[0] != done {
		return false, false
	}
	write, end := recoveryBody(then), recoveryBody(done)
	if len(write) != 2 || len(end) != 1 {
		return false, false
	}
	store, ok := write[0].(*ssa.Store)
	_, jumps := write[1].(*ssa.Jump)
	ret, returns := end[0].(*ssa.Return)
	if !ok || store.Addr != fn.FreeVars[0] || !jumps || !returns || len(ret.Results) != 0 {
		return false, false
	}
	v, ok := store.Val.(*ssa.Const)
	if !ok || v.Value.Kind() != constant.Bool || !constant.BoolVal(v.Value) {
		return false, false
	}
	return false, true
}

func callsRecover(call *ssa.Call) bool {
	f, ok := call.Call.Value.(*ssa.Builtin)
	return ok && f.Object() == types.Universe.Lookup("recover")
}

func recoveryBody(block *ssa.BasicBlock) []ssa.Instruction {
	return slices.DeleteFunc(slices.Clone(block.Instrs), func(ins ssa.Instruction) bool {
		_, debug := ins.(*ssa.DebugRef)
		return debug
	})
}

// soleCall returns the only operation of a single-block function
// when it calls another function and discards the result.
func soleCall(fn *ssa.Function) *ssa.Call {
	if len(fn.Blocks) != 1 || fn.Signature.Results().Len() != 0 {
		return nil
	}
	body := recoveryBody(fn.Blocks[0])
	if len(body) != 2 {
		return nil
	}
	if _, ok := body[1].(*ssa.Return); !ok {
		return nil
	}
	call, _ := body[0].(*ssa.Call)
	return call
}

// A checked recovery tests the builtin directly and returns without
// effects on its false branch. Check the panic branch separately.
func panicComparison(fn *ssa.Function) *ssa.BinOp {
	start := fn.Blocks[0]
	code := recoveryBody(start)
	if len(code) != 3 || len(start.Succs) != 2 {
		return nil
	}
	call, ok := code[0].(*ssa.Call)
	if !ok || !callsRecover(call) {
		return nil
	}
	cmp, ok := code[1].(*ssa.BinOp)
	if !ok || cmp.Op != token.EQL && cmp.Op != token.NEQ {
		return nil
	}
	x, y := cmp.X, cmp.Y
	if y == call {
		x, y = y, x
	}
	c, ok := y.(*ssa.Const)
	if x != call || !ok || !c.IsNil() {
		return nil
	}
	branch, ok := code[2].(*ssa.If)
	if !ok || branch.Cond != cmp {
		return nil
	}
	done := recoveryBody(start.Succs[1])
	if len(done) != 1 {
		return nil
	}
	if _, ok := done[0].(*ssa.Return); !ok {
		return nil
	}
	return cmp
}

// deferredPanic recognizes a constant panic, optionally guarded by a
// direct comparison of recover with nil. The caller resolves the body
// and rules out configured operations before using the result.
func deferredPanic(fn *ssa.Function) (*ssa.Panic, token.Token) {
	var block *ssa.BasicBlock
	var test token.Token
	switch len(fn.Blocks) {
	case 1:
		block = fn.Blocks[0]
	case 3:
		cmp := panicComparison(fn)
		if cmp == nil {
			return nil, 0
		}
		test, block = cmp.Op, fn.Blocks[0].Succs[0]
	default:
		return nil, 0
	}
	code := recoveryBody(block)
	if len(code) != 2 {
		return nil, 0
	}
	box, ok := code[0].(*ssa.MakeInterface)
	if !ok {
		return nil, 0
	}
	if _, literal := box.X.(*ssa.Const); !literal || !panicScalar(box.X) {
		return nil, 0
	}
	site, ok := code[1].(*ssa.Panic)
	if !ok || site.X != box {
		return nil, 0
	}
	return site, test
}
