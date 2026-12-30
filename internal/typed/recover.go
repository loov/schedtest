package typed

import (
	"fmt"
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
	payload bool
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
		if r.payload {
			value = "s.recovered(exit)"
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
	if !fixed.RuntimeAssertion(x) {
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
