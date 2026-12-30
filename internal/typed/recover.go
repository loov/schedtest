package typed

import (
	"go/constant"
	"go/token"
	"go/types"
	"strconv"

	fixed "github.com/loov/schedtest/internal/compiler"
	"golang.org/x/tools/go/ssa"
)

type recovery struct {
	d       *ssa.Defer
	dest    ssa.Value
	assign  bool
	landing int
	payload string
	missing *ssa.Panic
}

func (c *compiler) discardsRecovery(body *ssa.Function) bool {
	call := fixed.SoleCall(body)
	if call == nil {
		return false
	}
	if _, controlled := c.controls[call]; controlled {
		return false
	}
	b, ok := call.Call.Value.(*ssa.Builtin)
	return ok && b.Object() == types.Universe.Lookup("recover")
}

// The first registration runs last. On recovery there is no remaining
// work in this frame, so we can branch directly to SSA's recovery block.
func (c *compiler) planRecovery(d *ssa.Defer) bool {
	fn := d.Parent()
	if d.Block() != fn.Blocks[0] || len(d.Call.Args) != 0 {
		return false
	}
	for _, ins := range c.code(d.Block()) {
		if ins == d {
			break
		}
		if _, earlier := ins.(*ssa.Defer); earlier {
			return false
		}
	}
	r := recovery{d: d}
	if lit, ok := d.Call.Value.(*ssa.MakeClosure); ok {
		if !onlyDefer(lit, d) || c.intrinsic != nil && c.intrinsic(d.Call.StaticCallee()) {
			return false
		}
		if assign, ok := fixed.RecoverBool(lit); ok {
			r.assign = assign
		} else if fixed.StoresRecovery(lit) {
			r.payload = c.recoveredLiteral(d)
			if r.payload == "" {
				return false
			}
		} else {
			return false
		}
		r.dest = lit.Bindings[0]
	} else {
		body := c.closedFunction(&d.Call)
		if body == nil {
			return false
		}
		if site, test := fixed.DeferredPanic(body); site != nil && test == token.EQL {
			if !c.panicBox(site.X.(*ssa.MakeInterface)) {
				return false
			}
			r.missing = site
		} else if !c.discardsRecovery(body) {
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

func (c *compiler) emitRecovery(r recovery, i int) {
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
		if r.payload != "" {
			value = r.payload
		}
		c.line("%s=%s", c.cells[r.dest].reference(), value)
	}
	if r.assign {
		c.line("if panicking{")
	}
	if r.landing == 0 {
		c.line("*s=%s{pc:%d};return false}", c.name, c.lastPC+1)
		return
	}
	c.line("s.pending[level]&^=1<<%d;s.pc=%d", i, r.landing)
	if c.levels == nil {
		c.line("clear(s.callers[level:]);s.depth=%s(level)", word(c.depth).String())
	}
	if c.textPayload {
		c.line(`s.text=""`)
	}
	if c.payload {
		c.line("s.payload=0")
	}
	c.line("return true}")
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

// The only sources of the recovered value in this body are a literal
// panic and any later defers that replace it. Visit the registrations
// in source order. The first replacement runs last.
func (c *compiler) recoveredLiteral(d *ssa.Defer) string {
	fn := d.Parent()
	var replacement, site *ssa.Panic
	for _, ins := range c.code(fn.Blocks[0]) {
		switch x := ins.(type) {
		case *ssa.MakeClosure, *ssa.DebugRef, *ssa.MakeInterface:
		case *ssa.Defer:
			if x == d {
				continue
			}
			if use := c.mutex.uses[x]; use.cell != nil && use.op == c.mutex.lock {
				continue
			}
			op := c.deferredCalls[x]
			if op.site == nil || op.conditional {
				return ""
			}
			if replacement == nil {
				replacement = op.site
			}
		case *ssa.Panic:
			site = x
		default:
			return ""
		}
	}
	if site == nil {
		return ""
	}
	if replacement != nil {
		site = replacement
	}
	if fixed.IsNilPanic(site) {
		return "1"
	}
	box, ok := site.X.(*ssa.MakeInterface)
	if !ok {
		return ""
	}
	k, ok := box.X.(*ssa.Const)
	if !ok || !basicBox(k) {
		return ""
	}
	return strconv.Itoa(c.literalID(k))
}

// IDs 0 and 1 denote an empty interface and a PanicNilError.
// Include the dynamic type in the key: int8(0) and int(0) differ.
func (c *compiler) literalID(k *ssa.Const) int {
	k = normalized(k)
	for i, old := range c.literals {
		if types.Identical(k.Type(), old.Type()) && constant.Compare(k.Value, token.EQL, old.Value) {
			return i + 2
		}
	}
	c.literals = append(c.literals, k)
	return len(c.literals) + 1
}

func (c *compiler) box(v ssa.Value) {
	if c.boxes == nil {
		c.boxes = map[ssa.Value]bool{}
	}
	c.boxes[v] = true
	c.variable(v)
}

func basicBox(v ssa.Value) bool {
	_, ok := types.Unalias(v.Type()).(*types.Basic)
	return ok && scalar(v.Type())
}

func emptyInterface(t types.Type) bool {
	it, ok := t.Underlying().(*types.Interface)
	return ok && it.Empty()
}

// No arbitrary interfaces enter the comparable state. The compiler
// creates boxes only for basic comparisons and proven recoveries.
func comparisonBox(x *ssa.MakeInterface) bool {
	if _, ok := x.X.(*ssa.Const); !ok || !emptyInterface(x.Type()) || !basicBox(x.X) {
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
	if _, ok := types.Unalias(x.AssertedType).(*types.Basic); ok && scalar(x.AssertedType) {
		return true
	}
	// Only the success flag is supported for runtime.Error.
	pkg := x.Parent().Prog.ImportedPackage("runtime")
	if pkg == nil || !types.Identical(x.AssertedType, pkg.Pkg.Scope().Lookup("Error").Type()) {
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
	if !scalar(x.AssertedType) {
		c.line("%s=%s==1", ok, c.expr(x.X))
		return
	}
	c.line("%s,%s=%s,false", value, ok, zeroValue(x.AssertedType))
	c.line("switch %s{", c.expr(x.X))
	for i, k := range c.literals {
		if types.Identical(k.Type(), x.AssertedType) {
			c.line("case %d:%s,%s=%s(%s),true", i+2, value, ok, k.Type().Underlying(), c.expr(k))
		}
	}
	c.line("}")
}
