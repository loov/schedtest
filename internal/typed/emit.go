package typed

import (
	"fmt"
	"go/token"
	"go/types"
	"slices"
	"strings"

	codegen "github.com/loov/schedtest/internal/compiler"
	modelruntime "github.com/loov/schedtest/internal/runtime"
	"golang.org/x/tools/go/ssa"
)

func (c *compiler) jump(from, to *ssa.BasicBlock) {
	var lhs, rhs []string
	edgeMoves(from, to, func(phi *ssa.Phi, v ssa.Value) {
		lhs = append(lhs, c.vars[phi])
		if c.views.values[phi] {
			src, _ := c.actorDescriptor(v)
			rhs = append(rhs, src)
			return
		}
		if r := c.receivers[phi]; r != nil {
			i := r.index(c.concrete[v])
			rhs = append(rhs, fmt.Sprintf("%s{Kind:%d,V%d:%s}", r.layout, i, i, c.expr(v)))
			return
		}
		if factory := c.environments[phi]; factory != nil {
			rhs = append(rhs, fmt.Sprint(slices.Index(c.calls[factory], v.(*ssa.Call))))
			return
		}
		if c.alternatives[phi] != nil {
			rhs = append(rhs, fmt.Sprint(slices.Index(phi.Edges, v)))
			return
		}
		if c.refs.values[phi] {
			if k, ok := v.(*ssa.Const); ok && k.IsNil() {
				rhs = append(rhs, "0")
			} else {
				rhs = append(rhs, "1+"+c.referenceOperand(v))
			}
			return
		}
		if c.optional[phi] {
			rhs = append(rhs, fmt.Sprint(c.cells[v] != nil))
			return
		}
		if cell := c.cells[phi]; cell != nil && cell.array {
			rhs = append(rhs, fmt.Sprint(slices.Index(phi.Edges, v)))
			return
		}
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

func resultIndex(result ssa.Value) int {
	if part, ok := result.(*ssa.Extract); ok {
		return part.Index
	}
	return 0
}

func (c *compiler) expr(v ssa.Value) string {
	if c.lanes != nil && c.lanes.indices[v] {
		return c.lanes.row("id")
	}
	if k := c.known(v); k != nil {
		if codegen.IsTime(k.Type()) {
			return "(" + zeroValue(c.instantType()) + ")"
		}
		if k.Value == nil && c.valueRecord(k.Type()) {
			return "(" + zeroValue(k.Type().Underlying()) + ")"
		}
		return normalized(k).Value.ExactString()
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
	if c.bits && !c.linked {
		c.line(`import %sBits "math/bits"`, c.world)
	}
	if c.prints && !c.linked {
		c.line(`import %sFmt "fmt"`, c.world)
	}
	c.levels = c.staticStack()
	for _, m := range c.maps {
		m.emit(c)
	}
	c.channelCode()
	c.emitLeaves()
	c.emitChecks()
	if len(c.timers) > 0 {
		c.expireTimers(c.live)
	}
	after, fields := c.layout(c.live)
	c.emitBackingCopy()
	c.emitNodeCopy()
	c.line("var %sLabels = [...]string{", c.world)
	for _, actor := range c.entries {
		c.line("%q,", actor.label)
	}
	c.line("}")
	params, labels := "id int", c.world+"Labels"
	if c.dynamicLabels {
		params += ",labels []string"
		labels = "labels"
	}
	c.line("func (w *%s) Offer(%s)(string,int){ switch w.Actors[id].pc { case 0:return %s[id],1", c.world, params, labels)
	for _, g := range c.offers {
		if c.rw.foreign[g.ins] == g.pc {
			c.readerOffer(g)
			continue
		}
		if c.condOffer(g) {
			continue
		}
		if tm := c.timerReceive[g.ins]; tm != nil {
			c.line(`case %d:if due:=%s;due==0||due>w.Now{return "channel",0};return "channel",1`, g.pc, tm.due())
		} else if c.sleeping(g.ins) {
			c.line(`case %d:if w.Actors[id].wake>w.Now{return "sleep",0};return "wake",1`, g.pc)
		} else if c.dynamic[g.ins] != nil {
			c.line("case %d:return %q,w.Actors[id].choices", g.pc, g.label)
		} else if c.comm[g.ins] != nil {
			c.line("case %d:return %schannelOfferSSA(&w.Channels,id)", g.pc, c.world)
		} else if cell := c.blocked[g.pc]; cell != nil {
			test := "w.Shared." + cell.field
			if c.isOnce(cell.typ) {
				test += "==1"
			} else if c.isRW(cell.typ) {
				test = c.rwBlocked(g, test)
			} else if c.group.typ != nil && types.Identical(cell.typ, c.group.typ) {
				test += "!=0"
			}
			c.line("case %d: if %s{return %q,0};return %q,1", g.pc, test, g.label, g.label)
		} else {
			c.line("case %d: return %q,%d", g.pc, g.label, g.count)
		}
	}
	c.line("}; return \"\",0 }")
	if len(c.tracked) != 0 {
		c.line("func(w *%s) Resume(id,variant int){w.resume(id,variant,nil)}", c.world)
		c.line("func(w *%s) resume(id,variant int,j *%s){s:=&w.Actors[id]", c.world, codegen.Fragment("@st.Journal"))
	} else {
		c.line("func (w *%s) Resume(id,variant int){s:=&w.Actors[id]", c.world)
	}
	if len(c.nodes.kinds) > 0 {
		c.line("defer w.compactNodes()")
	}
	if c.views.pool != nil {
		c.line("defer w.compactBackings()")
	}
	if len(c.timers) > 0 {
		c.line("defer w.expire()")
	}
	if c.levels == nil {
		c.line("depth:=s.depth")
	}
	if len(c.gaps) > 0 {
		c.line("acted:=false")
	}
	var exhausted int
	if c.metered {
		exhausted = c.faultPC(fault{limit: true, text: fmt.Sprintf("no scheduling point within %d instructions", instructionLimit)})
		c.line("remaining:=%d; if s.pc!=0 {remaining--}", instructionLimit)
	}
	for _, v := range c.values {
		if !c.observers[v.Parent()] && !c.cleanup(v.Parent()) {
			c.line("var %s %s", c.vars[v], c.localType(v))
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
		if _, deferred := g.ins.(*ssa.Defer); deferred || c.cleanup(g.ins.Parent()) {
			c.line("case %d:goto unwind", g.pc)
		} else {
			c.line("case %d: goto resume%d", g.pc, g.pc)
		}
	}
	c.line("default: panic(\"invalid continuation\") }")

	for _, fn := range c.functions {
		for _, b := range fn.Blocks {
			if len(c.code(b)) == 0 || c.skipRecovery(b) {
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
						cost += leafCost(c.callee(call))
						if !c.gates[call] {
							continue
						}
						// A getter resumes at its load. Charge the
						// return and pop after the pause.
						cost -= 2
					}
					if ok || c.gates[ins] {
						n = i + 1
						break
					}
				}
				if c.metered {
					c.line("remaining-=%d;if remaining<0{*s=%s{pc:%d};return}", cost, c.name, exhausted)
				}
				for _, ins := range code[:n] {
					c.instruction(ins, after)
					for _, a := range c.nodes.release[ins] {
						c.line("clear(%s[:])", a.reference())
					}
				}
				code = code[n:]
			}
		}
	}
	c.resumeDefers()
	c.line("}")
	c.emitDefers(after)
	c.emitRecovered()
	// Finished actors have no continuation. Their terminal PC encodes
	// success, a resource limit or the precise fault, in that order.
	c.emitWorld(c.actorFields(fields))
	c.line("func(s *%s) Done()bool{return s.pc>%d}", c.name, c.lastPC)
	c.line("func(s *%s) Limited()bool{return s.limit()!=\"\"}", c.name)
	c.line(`func(s *%s) limit()string{switch s.pc{case %d:return "call depth exceeds %d frames"`, c.name, c.lastPC+2, c.limit)
	for i, f := range c.faults {
		if f.limit {
			c.line("case %d:return %q", c.lastPC+3+i, f.text)
		}
	}
	c.line(`};return ""}`)
	c.line("func (s *%s) Fault()(string,string,bool){switch s.pc{", c.name)
	for i, f := range c.faults {
		if f.limit {
			continue
		}
		if f.printed {
			c.line(`case %d:return %q+s.text,%q,%t`, c.lastPC+3+i, f.text, f.panicType, f.assertion)
			continue
		}
		if f.value != nil {
			c.payloadMessage(c.lastPC+3+i, f)
			continue
		}
		c.line("case %d: return %q,%q,%t", c.lastPC+3+i, f.text, f.panicType, f.assertion)
	}
	c.line("};return \"\",\"\",false}")
	if c.instant != nil && !c.linked {
		c.line("%s", modelruntime.InstantDeclarations(c.instant.String()))
	}
	return c.out.Bytes()
}

type fault struct {
	limit            bool
	printed          bool
	value            ssa.Value
	raised           ssa.Value
	suffix, negative string
	panicType        string
	text             string
	assertion        bool
}

func (c *compiler) fail(f fault) {
	if len(c.deferred) > 0 && (f.assertion || f.panicType != "") {
		if c.suspends {
			c.saveDepth()
		}
		c.line("w.release(id,s,len(s.pending)-1,%d%s)", c.faultPC(f), c.passActed())
		c.resumeRecovery()
	} else {
		c.recordFault(f)
	}
	c.line("return")
}

func (c *compiler) faultPC(f fault) int {
	c.faults = append(c.faults, f)
	return c.lastPC + 2 + len(c.faults)
}

func (c *compiler) recordFault(f fault) {
	c.line("*s=%s{pc:%d}", c.name, c.faultPC(f))
}

func (c *compiler) instruction(ins ssa.Instruction, after map[ssa.Instruction][]spill) {
	if call, ok := ins.(*ssa.Call); ok && !c.observers[call.Parent()] && c.depth == c.limit {
		if _, direct := c.direct[call]; direct {
			c.line("if int(depth)==%d{*s=%s{pc:%d};return}", c.limit, c.name, c.lastPC+2)
		}
	}
	if ptr := c.nilCheck(ins); ptr != nil {
		nilTest := "!" + c.vars[ptr]
		if c.nullableReference(ptr) || c.nodes.values[ptr] != nil {
			nilTest = c.vars[ptr] + "==0"
		}
		c.runtimeError(ins, nilTest, "invalid memory address or nil pointer dereference")
	}
	if c.sleeping(ins) {
		c.emitSleep(ins.(*ssa.Call), after[ins])
		return
	}
	if call, ok := ins.(*ssa.Call); ok && c.rw.foreign[ins] != 0 {
		c.releaseReader(call, after[ins])
		return
	}
	if c.cond.join[ins] != 0 {
		c.emitWait(ins.(*ssa.Call), after[ins])
		return
	}
	if (c.rw.drain[ins] != 0 || c.rw.reserve[ins] != 0 || c.rw.release[ins] != 0) && c.gates[ins] {
		c.emitWriter(ins.(*ssa.Call), after[ins])
		return
	}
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
		if v := c.choiceArrays[ins]; v != nil && c.dynamic[ins] != nil {
			c.line("s.choices=copy(s.names[:],%s)", v.reference())
		} else if v != nil {
			c.line("copy(s.names[:],%s[%d:%d])", v.backing.reference(), v.offset, v.offset+len(v.members))
		} else if n := c.dynamic[ins]; n != nil {
			c.saveChoices(ins, n)
		}
		c.saveDepth()
		c.save(after[ins])
		c.line("s.pc=%d;return;resume%d:", c.pc[ins], c.pc[ins])
		if c.choiceArrays[ins] != nil {
			c.line("s.names=[%d]string{}", c.maxNames)
		}
		if c.dynamic[ins] != nil {
			c.line("s.choices=0")
		}
		c.restore(after[ins])
		if c.gaps[ins] {
			c.line("execute%d:", c.pc[ins])
		} else if len(c.gaps) > 0 {
			if _, call := ins.(*ssa.Call); !call && c.comm[ins] == nil {
				c.line("acted=true")
			}
		}
	}
	c.execute(ins, after)
}
func (c *compiler) execute(ins ssa.Instruction, after map[ssa.Instruction][]spill) {
	if misuse := c.misuses[ins]; misuse != "" {
		c.line("%s", misuse)
		return
	}
	if m := c.mapOps[ins]; m != nil {
		c.emitMap(m, ins)
		return
	}
	if x, ok := ins.(*ssa.MakeMap); ok {
		if !c.cells[x].local {
			c.line("%s=%s{}", c.vars[x], c.mapAt(x).name)
		}
		return
	}
	if tm := c.timerOps[ins]; tm != nil {
		c.emitTimer(ins, tm)
		return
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
		c.registerDefer(x)
	case *ssa.RunDefers:
		c.runDefers(x, after[x])
	case *ssa.Alloc:
		if k := c.nodes.values[x]; k != nil {
			c.line("%s++;%s=%s", k.used.reference(), c.vars[x], k.used.reference())
			return
		}
		if p := c.views.pool; p != nil && x == p.alloc {
			c.line("%s=%d+%s*%d;%s++", c.vars[x], c.views.starts[p.rows[0]], p.used.reference(), len(p.rows[0].members), p.used.reference())
			return
		}
		if slots := c.refs.fresh[x]; slots != nil {
			c.emitFreshResult(x, slots)
			return
		}
		if v := c.cells[x]; v != nil {
			for _, f := range v.members {
				c.line("%s=%s", f.reference(), zeroValue(f.typ))
			}
			return
		}
		c.line("%s=%s", c.vars[x], zeroValue(c.localType(x)))
	case *ssa.Store:
		if c.localVariable(x.Addr) {
			c.line("%s=%s", c.vars[x.Addr], c.expr(x.Val))
			return
		}
		dst := c.cells[x.Addr]
		if c.nodeSlot(x.Addr) != nil {
			c.line("%s=%s", dst.reference(), c.nodeExpr(x.Val))
			return
		}
		if c.refs.slots[x.Addr] {
			if c.refs.shared[dst] || c.nullableReference(x.Val) {
				c.line("%s=%s", dst.reference(), c.referenceOperand(x.Val))
			} else if k, ok := x.Val.(*ssa.Const); ok && k.IsNil() {
				c.line("%s=0", dst.reference())
			} else {
				c.line("%s=1+%s", dst.reference(), c.referenceOperand(x.Val))
			}
			return
		}
		if h := c.views.headers[dst]; h != nil {
			c.emitViewStore(h, x.Val)
			return
		}
		if c.slotBacking(x.Addr) != nil {
			c.line("%s=%t", dst.reference(), c.cells[x.Val] != nil)
			return
		}
		if call, ok := x.Val.(*ssa.Call); ok && c.appends[call] != nil {
			dst = dst.target.length
		}
		c.line("%s=%s", dst.reference(), c.expr(x.Val))
		c.touch(dst)
	case *ssa.UnOp:
		if x.Op == token.MUL {
			if c.alternatives[x] != nil {
				if src := c.cells[x.X]; c.storedCallbacks[src] != nil {
					c.line("%s=%s", c.vars[x], src.reference())
				} else {
					c.line("%s=id", c.vars[x])
				}
				return
			}
			if c.views.values[x] {
				c.line("%s=%s", c.vars[x], c.views.headers[c.cells[x.X]].reference())
				return
			}
			if c.optional[x] || c.refs.slots[x.X] || c.nodes.values[x] != nil {
				c.line("%s=%s", c.vars[x], c.cells[x.X].reference())
				return
			}
			if v := c.cells[x]; v != nil {
				if v.length != nil && c.vars[x] != "" {
					c.line("%s=w.Shared.%s", c.vars[x], v.length.field)
				}
				return
			}
			if c.readRecord(x) {
				var fields []string
				for _, f := range c.cells[x.X].members {
					fields = append(fields, f.reference())
				}
				c.line("%s=%s{%s}", c.vars[x], x.Type().Underlying(), strings.Join(fields, ","))
				return
			}
			if c.localVariable(x.X) {
				c.line("%s=%s", c.vars[x], c.vars[x.X])
				return
			}
			c.line("%s=%s", c.vars[x], c.cells[x.X].reference())
			return
		}
		c.arithmetic(x)
	case *ssa.Field:
		f := x.X.Type().Underlying().(*types.Struct).Field(x.Field)
		c.line("%s=%s.%s", c.vars[x], c.expr(x.X), f.Name())
	case *ssa.IndexAddr:
		if c.views.values[x.X] {
			c.emitViewIndex(x)
		} else {
			c.emitIndex(x)
		}
	case *ssa.ChangeType:
		if scalar(x.Type()) {
			c.line("%s=%s", c.vars[x], c.expr(x.X))
		}
	case *ssa.TypeAssert:
		c.unbox(x)
	case *ssa.MakeInterface:
		if c.boxes[x] {
			c.line("%s=%s", c.vars[x], c.boxed(x.X))
		} else if c.concrete[x] != nil {
			c.line("%s=%s", c.vars[x], c.expr(x.X))
		}
	case *ssa.Slice:
		if c.views.values[x] {
			c.emitReslice(x)
		} else if c.vars[x] != "" {
			c.emitElementView(x)
		} else if c.cells[x] == nil {
			c.emitSliceGuard(x)
		}
	case *ssa.FieldAddr:
		if c.nodes.values[x.X] != nil && !c.observers[x.Parent()] {
			c.runtimeError(x, c.vars[x.X]+"==0", "invalid memory address or nil pointer dereference")
		}
		return
	case *ssa.DebugRef, *ssa.Extract, *ssa.Phi:
		// Literal panic payloads are emitted at the panic site.
	case *ssa.BinOp, *ssa.Convert:
		c.arithmetic(x)
	case *ssa.If:
		next := x.Block().Succs
		if len(c.code(next[0])) == 0 {
			c.jump(x.Block(), next[1])
			return
		}
		if len(c.code(next[1])) == 0 {
			c.jump(x.Block(), next[0])
			return
		}
		c.line("if %s {", c.expr(x.Cond))
		c.jump(x.Block(), next[0])
		c.line("}")
		c.jump(x.Block(), next[1])
	case *ssa.Jump:
		c.jump(x.Block(), x.Block().Succs[0])
	case *ssa.Panic:
		c.emitPanic(x)
	case *ssa.Call:
		c.emitCall(x, after[x])
	case *ssa.Return:
		c.emitReturn(x)
	default:
		panic(fmt.Sprintf("missing emission for %T", ins))
	}
}

// Keep the stack pointer local while running. Only a suspension
// exposes the current depth to another invocation of Resume.
func (c *compiler) saveDepth() {
	if c.levels == nil {
		c.line("s.depth=depth")
	}
}

func (c *compiler) save(live []spill) {
	for _, f := range live {
		if f.save != "" {
			c.line("%s", f.save)
		}
	}
}

func (c *compiler) restore(live []spill) {
	for _, f := range live {
		c.line("%s", f.restore)
	}
}

func (c *compiler) emitCall(x *ssa.Call, live []spill) {
	if failure, ok := c.failures[x]; ok {
		c.emitAssertion(failure)
		return
	}
	name := extremum(x)
	if c.bits && c.callee(x) == x.Call.Value && codegen.BitCall(x) {
		pkg := c.world + "Bits"
		if c.linked {
			pkg = codegen.Fragment("@bits")
		}
		name = pkg + "." + x.Call.StaticCallee().Name()
	}
	if name != "" {
		args := make([]string, len(x.Call.Args))
		for i, v := range x.Call.Args {
			args[i] = c.expr(v)
		}
		call := fmt.Sprintf("%s(%s)", name, strings.Join(args, ","))
		if scalar(x.Type()) {
			c.line("%s=%s", c.vars[x], call)
		} else {
			c.tuple(x, 2, call)
		}
		return
	}
	if c.observers[x.Parent()] {
		if i := slices.Index(c.checkHelpers, c.callee(x)); i >= 0 {
			c.emitCheckCall(x, i)
			return
		}
	}
	if op := c.clockOps[x]; op != 0 {
		c.emitTime(x, op)
		return
	}
	if v := c.cond.ops[x]; v != nil {
		c.notify(x, v)
		return
	}
	if op, v := c.groupOperation(x); v != nil {
		c.emitGroup(x, op, v)
		return
	}
	if kind, _, dst := c.atomicOp(x); kind != "" {
		codegen.EmitAtomic(c.line, kind, dst.reference(), x, c.expr)
		if kind != "Load" {
			c.touch(dst)
		}
		if len(c.gaps) > 0 && !c.observers[x.Parent()] {
			c.line("acted=true")
		}
		return
	}
	if sliceCopy(x) {
		c.emitCopy(x)
		return
	}
	if stores := c.appends[x]; stores != nil {
		c.emitAppend(x, stores)
		return
	}
	if i := c.viewSize(x); i != 0 {
		c.line("%s=%s[%d]", c.vars[x], c.vars[x.Call.Args[0]], i)
		return
	}
	if lengthOf(x) {
		arg := x.Call.Args[0]
		if textType(arg.Type()) {
			c.line("%s=len(%s)", c.vars[x], c.expr(arg))
			return
		}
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
	if use, ok := c.mutex.uses[x]; ok {
		c.emitMutex(x, use)
		return
	}
	if c.callee(x).Object() == c.index {
		c.line("%s=id", c.vars[x])
		return
	}
	if _, _, ok := c.formats.Lookup(x); ok {
		c.line("%s=%s", c.vars[x], c.formats.Expression(x, c.expr))
		return
	}
	pc := c.pc[x]
	target := c.callee(x)
	if c.gates[x] {
		if target.Object() == c.step {
			c.line("%s=true", c.vars[x])
		} else {
			c.line("%s=variant", c.vars[x])
		}
		return
	}
	once := c.once.calls[x]
	if once.state != nil {
		c.save(live)
		c.saveDepth()
		c.line("s.pc=%d;return;resume%d:", once.gate, once.gate)
		c.line("if %s==2{goto resume%d}; %s=1", once.state.reference(), pc, once.state.reference())
	}
	if c.depth == c.limit {
		c.line("if int(depth) == len(s.callers) { *s=%s{pc:%d};return }", c.name, c.lastPC+2)
	}
	if once.state == nil {
		c.save(live)
	}
	if c.levels == nil {
		c.line("s.callers[depth]=%d; depth++", pc)
	}
	if c.environments[x.Call.Value] != nil {
		c.line("s.environment=%s", c.expr(x.Call.Value))
	}
	if choices := c.dispatch[x]; choices != nil {
		key := c.expr(x.Call.Value)
		if x.Call.IsInvoke() {
			key += ".Kind"
		}
		c.line("switch %s{", key)
		for i, fn := range choices {
			c.line("case %d:", i)
			c.assignArguments(x, fn)
			c.line("goto block%d", c.blocks[fn.Blocks[0]])
		}
		c.line("default:panic(\"invalid callback index\")}")
	} else {
		c.assignArguments(x, target)
		c.line("goto block%d", c.blocks[target.Blocks[0]])
	}
	if once.state == nil && !slices.ContainsFunc(c.targets(x), c.returns) {
		return
	}
	c.line("resume%d:", pc)
	if c.environments[x.Call.Value] != nil {
		c.line("s.environment=0")
	}
	if once.state != nil {
		c.line("%s=2", once.state.reference())
	}
	c.restore(live)
}

func (c *compiler) assignArguments(x *ssa.Call, target *ssa.Function) {
	// A recursive call can permute its arguments. Evaluate them together.
	var lhs, rhs []string
	args := c.arguments(x)
	for j, p := range target.Params {
		if c.vars[p] == "" {
			continue
		}
		lhs = append(lhs, c.vars[p])
		arg := args[j]
		if r := c.receivers[arg]; j == 0 && x.Call.IsInvoke() && r != nil {
			rhs = append(rhs, fmt.Sprintf("%s.V%d", c.expr(arg), r.index(p.Type())))
			continue
		}
		if choices := c.alternatives[p]; choices != nil && c.alternatives[arg] == nil {
			rhs = append(rhs, fmt.Sprint(slices.Index(choices, c.functionBody(arg))))
			continue
		}
		if c.views.values[p] {
			src, _ := c.viewOperand(arg)
			rhs = append(rhs, src)
			continue
		}
		if c.refs.values[p] {
			rhs = append(rhs, c.referenceOperand(arg))
			continue
		}
		if m := c.mapAt(p); m != nil && m.local == p {
			rhs = append(rhs, fmt.Sprintf("%s(%s)", m.name, c.expr(arg)))
			continue
		}
		if cell := c.cells[arg]; cell != nil && cell.indexValue != nil {
			arg = cell.indexValue
		}
		rhs = append(rhs, c.expr(arg))
	}
	if len(lhs) > 0 {
		c.line("%s=%s", strings.Join(lhs, ","), strings.Join(rhs, ","))
	}
}

func (c *compiler) clearLocal(v *cell) {
	if scalar(v.typ) {
		c.line("%s=%s", v.reference(), zeroValue(v.typ))
		return
	}
	for _, f := range v.members {
		c.line("%s=%s", f.reference(), zeroValue(f.typ))
	}
}

// A return and a recovered panic both drop the actor's private storage.
// The shared unwinder can finish any actor, so fn may be nil.
func (c *compiler) finishActor(fn *ssa.Function) {
	c.retainPublications(fn)
	// Locks held at exit become anonymous. Their counts stay put.
	for _, v := range c.shared {
		if c.rw.owners[v] {
			c.line("%s.Owners[id]=0", v.reference())
		}
	}
}

func (c *compiler) emitReturn(x *ssa.Return) {
	if c.actors[x.Parent()] {
		c.finishActor(x.Parent())
		c.line("*s=%s{pc:%d};return", c.name, c.lastPC+1)
		return
	}
	if c.metered {
		c.line("remaining--")
	}
	// An address private to this invocation dies with the frame. The
	// return values have already been loaded into ordinary registers.
	for _, a := range c.localOwners {
		if a.Parent() != x.Parent() {
			continue
		}
		c.clearLocal(c.cells[a])
	}
	calls := c.calls[x.Parent()]
	if c.levels != nil {
		c.returnTo(x, calls[0])
		return
	}
	// A popped frame must not distinguish otherwise identical snapshots.
	c.line("depth--;{caller:=s.callers[depth];s.callers[depth]=0;switch caller{")
	for _, call := range calls {
		c.line("case %d:", c.pc[call])
		c.returnTo(x, call)
	}
	c.line("default: panic(\"invalid caller\") }}")
}

func (c *compiler) returnTo(x *ssa.Return, call *ssa.Call) {
	if len(c.refs.fresh) != 0 {
		c.dropUnusedResults(x, call)
	}
	if c.factories[x.Parent()] != nil {
		c.line("goto resume%d", c.pc[call])
		return
	}
	var lhs, rhs []string
	for _, result := range results(call) {
		if c.callbacks[result] != nil {
			continue
		}
		if v := c.cells[result]; v != nil && v.indexValue == nil {
			continue
		}
		i := resultIndex(result)
		lhs = append(lhs, c.vars[result])
		if c.views.values[result] {
			src, _ := c.viewOperand(x.Results[i])
			rhs = append(rhs, src)
		} else if slot, ok := c.refs.captured[call]; ok {
			rhs = append(rhs, fmt.Sprint(slot))
		} else if c.refs.values[result] {
			rhs = append(rhs, c.referenceOperand(x.Results[i]))
		} else if v := c.cells[result]; v != nil && v.indexValue == result {
			rhs = append(rhs, c.cells[x.Results[i]].subscript)
		} else {
			rhs = append(rhs, c.expr(x.Results[i]))
		}
	}
	if len(lhs) > 0 {
		c.line("%s=%s", strings.Join(lhs, ","), strings.Join(rhs, ","))
	}
	c.line("goto resume%d", c.pc[call])
}

func (c *compiler) returns(fn *ssa.Function) bool {
	return slices.ContainsFunc(fn.Blocks, func(b *ssa.BasicBlock) bool {
		code := c.code(b)
		if len(code) == 0 {
			return false
		}
		_, ok := code[len(code)-1].(*ssa.Return)
		return ok && !c.skipRecovery(b)
	})
}
