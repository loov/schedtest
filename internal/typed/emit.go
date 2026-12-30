package typed

import (
	"fmt"
	"go/token"
	"go/types"
	"path/filepath"
	"slices"
	"strings"

	fixed "github.com/loov/schedtest/internal/compiler"
	"golang.org/x/tools/go/ssa"
)

func (c *compiler) jump(from, to *ssa.BasicBlock) {
	var lhs, rhs []string
	edgeMoves(from, to, func(phi *ssa.Phi, v ssa.Value) {
		lhs = append(lhs, c.vars[phi])
		rhs = append(rhs, c.expr(v))
	})
	if len(lhs) > 0 {
		c.line("%s=%s", strings.Join(lhs, ","), strings.Join(rhs, ","))
	}
	c.line("goto block%d", c.blocks[to])
}

// Tuple projections are definitions at the call. A recursive return
// writes all its results together, even if some projections are unused.
func results(call ssa.Value) []ssa.Value {
	if _, tuple := call.Type().(*types.Tuple); !tuple {
		return []ssa.Value{call}
	}
	var values []ssa.Value
	for _, user := range *call.Referrers() {
		if v, ok := user.(*ssa.Extract); ok {
			values = append(values, v)
		}
	}
	return values
}

func (c *compiler) expr(v ssa.Value) string {
	if k, ok := v.(*ssa.Const); ok {
		return k.Value.ExactString()
	}
	if call, ok := v.(*ssa.Call); ok {
		if n, ok := c.size(call); ok {
			return fmt.Sprintf("%d", n)
		}
	}
	return c.vars[v]
}

func (c *compiler) line(format string, args ...any) {
	fmt.Fprintf(&c.out, format+"\n", args...)
}

func (c *compiler) emit() []byte {
	c.depth = c.stackDepth()
	c.levels = c.staticStack()
	c.metered = c.needsMeter()
	c.emitWorld()
	c.channelCode()
	c.emitLeaves()
	c.emitChecks()
	c.line("type %s struct{", c.name)
	after := c.layout(c.liveAcross())
	if c.bounds {
		c.line("badIndex uint64")
	}
	c.line("pc %sPC", c.name)
	if c.levels == nil {
		c.line("depth %s", word(c.depth))
		c.line("callers [%d]%s", c.depth, word(len(c.pc)))
	}
	c.pending()
	c.line("}")
	c.line("var %sLabels = [...]string{", c.world)
	for _, actor := range c.entries {
		c.line("%q,", actor.label)
	}
	c.line("}")
	c.line("func (w *%s) Offer(id int)(string,int){ switch w.Actors[id].pc { case 0:return %sLabels[id],1", c.world, c.world)
	for _, g := range c.offers {
		if c.comm[g.ins] != nil {
			c.line("case %d:return %schannelOfferSSA(&w.Channels,id)", g.pc, c.world)
		} else if cell := c.blocked[g.pc]; cell != nil {
			test := "w.Shared." + cell.field
			if c.group.typ != nil && types.Identical(cell.typ, c.group.typ) {
				test += "!=0"
			}
			c.line("case %d: if %s{return %q,0};return %q,1", g.pc, test, g.label, g.label)
		} else {
			c.line("case %d: return %q,%d", g.pc, g.label, g.count)
		}
	}
	c.line("}; return \"\",0 }")
	c.line("func (w *%s) Resume(id,variant int){s:=&w.Actors[id]", c.world)
	if len(c.gaps) > 0 {
		c.line("acted:=false")
	}
	if c.metered {
		c.line("remaining:=%d; if s.pc!=0 {remaining--}", instructionLimit)
	}
	for _, v := range c.values {
		if !c.observers[v.Parent()] {
			c.line("var %s %s", c.vars[v], localType(v))
		}
	}
	c.line("switch s.pc {case 0:")
	if len(c.actors) == 1 {
		c.line("goto block%d", c.blocks[c.entries[0].fn.Blocks[0]])
	} else {
		c.line("switch id {")
		for i, actor := range c.entries {
			c.line("case %d: goto block%d", i, c.blocks[actor.fn.Blocks[0]])
		}
		c.line("}")
	}
	for _, g := range c.offers {
		c.line("case %d: goto resume%d", g.pc, g.pc)
	}
	c.line("default: panic(\"invalid continuation\") }")

	for _, fn := range c.functions {
		for _, b := range fn.Blocks {
			if b == fn.Recover && len(b.Preds) == 0 {
				continue
			}
			c.line("block%d:", c.blocks[b])
			// Charge straight-line runs together. A pause resets the budget,
			// so no charge can cross a call.
			for code := c.code(b); len(code) > 0; {
				n, cost := len(code), 0
				for i, ins := range code {
					switch ins.(type) {
					case *ssa.DebugRef, *ssa.Phi:
						continue
					}
					cost++
					call, ok := ins.(*ssa.Call)
					if _, direct := c.direct[call]; direct {
						cost += leafCost(call.Call.StaticCallee())
						continue
					}
					if ok || c.gates[ins] {
						n = i + 1
						break
					}
				}
				if c.metered {
					c.line("remaining-=%d;if remaining<0{*s=%s{pc:%d};return}", cost, c.name, len(c.pc)+2)
				}
				for _, ins := range code[:n] {
					c.instruction(ins, after)
				}
				code = code[n:]
			}
		}
	}
	c.line("}")
	c.emitDefers()
	// Finished actors have no continuation. Their terminal PC encodes
	// success, a resource limit or the precise fault, in that order.
	pcType := "int"
	if c.levels != nil && len(c.deferred) > 0 && len(c.deferred) <= 32 {
		pcType = "uint32"
	} else if c.levels == nil {
		pcType = word(len(c.pc) + 2 + len(c.faults))
	}
	c.line("type %sPC = %s", c.name, pcType)
	c.line("func(s *%s) Done()bool{return s.pc>%d}", c.name, len(c.pc))
	c.line("func(s *%s) Limited()bool{return s.pc==%d}", c.name, len(c.pc)+2)
	c.line("func (s *%s) Fault()(string,string,bool){switch s.pc{", c.name)
	for i, f := range c.faults {
		if f.index != nil {
			c.indexMessage(len(c.pc)+3+i, f)
			continue
		}
		c.line("case %d: return %q,%q,%t", len(c.pc)+3+i, f.text, f.panicType, f.assertion)
	}
	c.line("};return \"\",\"\",false}")
	return c.out.Bytes()
}

type fault struct {
	index     *ssa.IndexAddr
	panicType string
	text      string
	assertion bool
}

func (c *compiler) unwind() {
	if len(c.deferred) > 0 {
		// Popped levels are cleared by release. Empty levels at the
		// top of the stack have no effect during panic unwinding.
		c.line("for i:=len(s.pending)-1;i>=0;i--{if !w.release(s,i%s){return}}", c.passActed())
	}
}
func (c *compiler) fail(f fault) {
	if f.assertion || f.panicType != "" {
		c.unwind()
	}
	c.recordFault(f)
	c.line("return")
}

func (c *compiler) recordFault(f fault) {
	c.faults = append(c.faults, f)
	c.line("*s=%s{pc:%d}", c.name, len(c.pc)+2+len(c.faults))
}

func (c *compiler) instruction(ins ssa.Instruction, after map[ssa.Instruction][]spill) {
	if op := c.comm[ins]; op != nil {
		c.park(op)
	}
	if c.gates[ins] {
		if c.gaps[ins] {
			skip := "!acted"
			if x, ok := ins.(*ssa.Call); ok {
				if op, v := c.groupOperation(x); v != nil && op == c.group.add {
					skip += "||" + c.expr(x.Call.Args[1]) + "<=0"
				}
			}
			c.line("if %s{goto execute%d}", skip, c.pc[ins])
		}
		c.save(after[ins])
		c.line("s.pc=%d;return;resume%d:", c.pc[ins], c.pc[ins])
		c.restore(after[ins])
		if c.gaps[ins] {
			c.line("execute%d:", c.pc[ins])
		} else if len(c.gaps) > 0 {
			if _, call := ins.(*ssa.Call); !call && c.comm[ins] == nil {
				c.line("acted=true")
			}
		}
	}
	if c.comm[ins] != nil {
		c.transfer(ins)
		return
	}
	if c.omit[ins] {
		return
	}
	switch x := ins.(type) {
	case *ssa.Defer:
		c.line("s.pending[%s]|=1<<%d", c.level(x.Parent()), slices.Index(c.deferred, x))
	case *ssa.RunDefers:
		c.line("if !w.release(s,%s%s){return}", c.level(x.Parent()), c.passActed())
	case *ssa.Alloc:
		c.line("%s=%s", c.vars[x], zeroValue(localType(x)))
	case *ssa.Store:
		if _, ok := x.Addr.(*ssa.Alloc); ok {
			c.line("%s=%s", c.vars[x.Addr], c.expr(x.Val))
			return
		}
		dst := c.cells[x.Addr]
		if call, ok := x.Val.(*ssa.Call); ok && c.appends[call] != nil {
			dst = dst.target.length
		}
		c.line("w.Shared.%s=%s", dst.field, c.expr(x.Val))
	case *ssa.UnOp:
		if x.Op == token.MUL {
			if v := c.cells[x]; v != nil {
				if v.length != nil && c.vars[x] != "" {
					c.line("%s=w.Shared.%s", c.vars[x], v.length.field)
				}
				return
			}
			if _, ok := x.X.(*ssa.Alloc); ok {
				c.line("%s=%s", c.vars[x], c.vars[x.X])
				return
			}
			c.line("%s=w.Shared.%s", c.vars[x], c.cells[x.X].field)
			return
		}
		c.arithmetic(x)
	case *ssa.IndexAddr:
		c.emitIndex(x)
	case *ssa.ChangeType, *ssa.Slice, *ssa.FieldAddr, *ssa.DebugRef, *ssa.MakeInterface, *ssa.Extract, *ssa.Phi:
		// Literal panic payloads are emitted at the panic site.
	case *ssa.BinOp, *ssa.Convert:
		c.arithmetic(x)
	case *ssa.If:
		next := x.Block().Succs
		c.line("if %s {", c.expr(x.Cond))
		c.jump(x.Block(), next[0])
		c.line("}")
		c.jump(x.Block(), next[1])
	case *ssa.Jump:
		c.jump(x.Block(), x.Block().Succs[0])
	case *ssa.Panic:
		msg, _ := literal(x.X.(*ssa.MakeInterface).X)
		pos := x.Parent().Prog.Fset.Position(x.Pos())
		message := fmt.Sprintf("%s:%d %s: panic: %s", filepath.Base(pos.Filename), pos.Line, x.Parent().Name(), msg)
		c.fail(fault{text: message, panicType: "string"})
	case *ssa.Call:
		c.emitCall(x, after[x])
	case *ssa.Return:
		c.emitReturn(x)
	default:
		panic(fmt.Sprintf("missing emission for %T", ins))
	}
}

func (c *compiler) save(live []spill) {
	for _, f := range live {
		if f.zero != "" {
			c.line("%s=%s", f.slot, f.local)
		}
	}
}

func (c *compiler) restore(live []spill) {
	for _, f := range live {
		c.line("%s=%s", f.local, f.slot)
		if f.zero != "" {
			c.line("%s=%s", f.slot, f.zero)
		}
	}
}

func (c *compiler) emitCall(x *ssa.Call, live []spill) {
	if op, v := c.groupOperation(x); v != nil {
		c.emitGroup(x, op, v)
		return
	}
	if kind, _, dst := c.atomicOp(x); kind != "" {
		fixed.EmitAtomic(c.line, kind, "w.Shared."+dst.field, x, c.expr)
		if len(c.gaps) > 0 && !c.observers[x.Parent()] {
			c.line("acted=true")
		}
		return
	}
	if stores := c.appends[x]; stores != nil {
		c.emitAppend(x, stores)
		return
	}
	if lengthOf(x) {
		arg := x.Call.Args[0]
		if v := c.cells[arg]; v != nil && v.length != nil {
			c.line("%s=%s", c.vars[x], c.expr(arg))
			return
		}
	}
	if c.channelResult(x) {
		return
	}
	if _, ok := c.size(x); ok {
		return
	}
	if i, ok := c.direct[x]; ok {
		c.emitLeaf(x, i)
		return
	}
	if obj := x.Call.StaticCallee().Object(); obj != nil && (obj == c.mutex.lock || obj == c.mutex.unlock) {
		c.emitMutex(x)
		return
	}
	if x.Call.StaticCallee().Object() == c.index {
		c.line("%s=id", c.vars[x])
		return
	}
	if failure, ok := c.failures[x]; ok {
		c.fail(fault{text: failure, assertion: true})
		return
	}
	pc := c.pc[x]
	target := x.Call.StaticCallee()
	if c.gates[x] {
		if target.Object() == c.step {
			c.line("%s=true", c.vars[x])
		} else {
			c.line("%s=variant", c.vars[x])
		}
		return
	}
	if c.depth == c.limit {
		c.line("if int(s.depth) == len(s.callers) { *s=%s{pc:%d};return }", c.name, len(c.pc)+2)
	}
	c.save(live)

	if c.levels == nil {
		c.line("s.callers[s.depth]=%d; s.depth++", pc)
	}
	// A recursive call can permute its arguments. Evaluate them together.
	var lhs, rhs []string
	for j, p := range target.Params {
		if c.vars[p] == "" {
			continue
		}
		lhs = append(lhs, c.vars[p])
		rhs = append(rhs, c.expr(x.Call.Args[j]))
	}
	if len(lhs) > 0 {
		c.line("%s=%s", strings.Join(lhs, ","), strings.Join(rhs, ","))
	}
	c.line("goto block%d", c.blocks[target.Blocks[0]])
	if !slices.ContainsFunc(target.Blocks, func(b *ssa.BasicBlock) bool {
		_, ok := b.Instrs[len(b.Instrs)-1].(*ssa.Return)
		return ok && b != target.Recover
	}) {
		return
	}
	c.line("resume%d:", pc)
	c.restore(live)
}

func (c *compiler) emitReturn(x *ssa.Return) {
	if c.actors[x.Parent()] {
		c.line("*s=%s{pc:%d};return", c.name, len(c.pc)+1)
		return
	}
	if c.metered {
		c.line("remaining--")
	}
	calls := c.calls[x.Parent()]
	if c.levels != nil {
		c.returnTo(x, calls[0])
		return
	}
	// A popped frame must not distinguish otherwise identical snapshots.
	c.line("s.depth--;switch s.callers[s.depth]{")
	for _, call := range calls {
		c.line("case %d: s.callers[s.depth]=0", c.pc[call])
		c.returnTo(x, call)
	}
	c.line("default: panic(\"invalid caller\") }")
}

func (c *compiler) returnTo(x *ssa.Return, call *ssa.Call) {
	var lhs, rhs []string
	for _, result := range results(call) {
		i := 0
		if v, ok := result.(*ssa.Extract); ok {
			i = v.Index
		}
		lhs = append(lhs, c.vars[result])
		rhs = append(rhs, c.expr(x.Results[i]))
	}
	if len(lhs) > 0 {
		c.line("%s=%s", strings.Join(lhs, ","), strings.Join(rhs, ","))
	}
	c.line("goto resume%d", c.pc[call])
}
