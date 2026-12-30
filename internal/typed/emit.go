package typed

import (
	"fmt"
	"go/format"
	"go/types"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/tools/go/ssa"
)

type liveSet map[ssa.Value]bool

// Each control-flow graph must be acyclic for now. Recursion goes
// through the bounded call stack, never through an edge in this walk.
// Save just the values needed after a call. In particular its result
// does not exist until the caller resumes.
func (c *compiler) liveAcross() (map[*ssa.Call]liveSet, error) {
	after := make(map[*ssa.Call]liveSet)
	entry := make(map[*ssa.BasicBlock]liveSet)
	var visit func(*ssa.BasicBlock) error
	visit = func(b *ssa.BasicBlock) error {
		if in, ok := entry[b]; ok {
			if in == nil {
				return at(b.Parent(), b.Instrs[0].Pos(), "loop in typed actor")
			}
			return nil
		}
		entry[b] = nil
		live := liveSet{}
		for _, next := range b.Succs {
			if err := visit(next); err != nil {
				return err
			}
			maps.Copy(live, entry[next])
		}
		for _, ins := range slices.Backward(b.Instrs) {
			if _, debug := ins.(*ssa.DebugRef); debug || c.omit[ins] {
				continue
			}
			if _, ok := ins.(*ssa.Extract); ok {
				continue
			}
			if v, ok := ins.(ssa.Value); ok {
				delete(live, v)
			}
			if call, ok := ins.(*ssa.Call); ok {
				for _, result := range results(call) {
					delete(live, result)
				}
				after[call] = maps.Clone(live)
			}
			for _, p := range ins.Operands(nil) {
				if p != nil && c.vars[*p] != "" {
					live[*p] = true
				}
			}
		}
		entry[b] = live
		return nil
	}
	for _, fn := range c.functions {
		if err := visit(fn.Blocks[0]); err != nil {
			return nil, err
		}
	}
	return after, nil
}

// Tuple projections are definitions at the call. A recursive return
// writes all its results together, even if some projections are unused.
func results(call *ssa.Call) []ssa.Value {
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
	return c.vars[v]
}

func (c *compiler) line(format string, args ...any) {
	fmt.Fprintf(&c.out, format+"\n", args...)
}

func (c *compiler) emit() ([]byte, error) {
	after, err := c.liveAcross()
	if err != nil {
		return nil, err
	}
	saved := liveSet{}
	for _, live := range after {
		maps.Copy(saved, live)
	}
	frame := c.name + "Frame"
	c.line("type %s struct{ pc int", frame)
	for _, v := range c.values {
		if saved[v] {
			c.line("%s %s", c.vars[v], types.Unalias(v.Type()))
		}
	}
	c.line("}")
	c.line("type %s struct{ stack [%d]%s; depth int; Fault string; Limited, Assertion bool }", c.name, c.depth+1, frame)
	c.line("func (s *%s) Offer()(string,int){ switch s.stack[s.depth].pc {", c.name)
	for _, g := range c.offers {
		c.line("case %d: return %q,%d", g.pc, g.label, g.count)
	}
	c.line("}; return \"\",0 }")
	c.line("func (s *%s) Resume(variant int){", c.name)
	for _, v := range c.values {
		c.line("var %s %s", c.vars[v], types.Unalias(v.Type()))
	}
	c.line("switch s.stack[s.depth].pc {")
	for _, g := range c.offers {
		c.line("case %d: goto resume%d", g.pc, g.pc)
	}
	c.line("default: panic(\"invalid continuation\") }")
	c.line("resume0: goto block0")
	for _, fn := range c.functions {
		for _, b := range fn.Blocks {
			c.line("block%d:", c.blocks[b])
			for _, ins := range b.Instrs {
				c.instruction(ins, after)
			}
		}
	}
	c.line("}")
	return format.Source(c.out.Bytes())
}

func (c *compiler) instruction(ins ssa.Instruction, after map[*ssa.Call]liveSet) {
	if c.omit[ins] {
		return
	}
	switch x := ins.(type) {
	case *ssa.UnOp:
		c.line("%s=%s %s", c.vars[x], x.Op, c.expr(x.X))
	case *ssa.DebugRef, *ssa.MakeInterface, *ssa.Extract:
		// Literal panic payloads are emitted at the panic site.
	case *ssa.BinOp:
		c.line("%s = %s %s %s", c.vars[x], c.expr(x.X), x.Op, c.expr(x.Y))
	case *ssa.If:
		next := x.Block().Succs
		c.line("if %s {goto block%d};goto block%d", c.expr(x.Cond), c.blocks[next[0]], c.blocks[next[1]])
	case *ssa.Jump:
		c.line("goto block%d", c.blocks[x.Block().Succs[0]])
	case *ssa.Panic:
		msg, _ := literal(x.X.(*ssa.MakeInterface).X)
		pos := x.Parent().Prog.Fset.Position(x.Pos())
		fault := fmt.Sprintf("%s:%d %s: panic: %s", filepath.Base(pos.Filename), pos.Line, x.Parent().Name(), msg)
		c.line("*s=%s{Fault:%q};s.stack[0].pc=-1;return", c.name, fault)
	case *ssa.Call:
		c.emitCall(x, after[x])
	case *ssa.Return:
		c.emitReturn(x)
	default:
		panic(fmt.Sprintf("missing emission for %T", ins))
	}
}

// A choice returns to the scheduler. A helper jumps directly to its
// body. Both resume at the instruction following the call with the
// caller's live locals restored.
func (c *compiler) emitCall(x *ssa.Call, live liveSet) {
	if failure, ok := c.failures[x]; ok {
		c.line("*s=%s{Fault:%q, Assertion:true}; s.stack[0].pc=-1;return", c.name, failure)
		return
	}
	var fields []string
	for v := range live {
		fields = append(fields, c.vars[v])
	}
	slices.Sort(fields)
	pc := c.pc[x]
	c.line("s.stack[s.depth]=%sFrame{pc:%d,", c.name, pc)
	for _, name := range fields {
		c.line("%s:%s,", name, name)
	}
	c.line("}")

	target := x.Call.StaticCallee()
	switch target.Object() {
	case c.step:
		c.line("return; resume%d: %s=true", pc, c.vars[x])
	case c.choose:
		c.line("return; resume%d: %s=variant", pc, c.vars[x])
	default:
		c.line("if s.depth == len(s.stack)-1 { *s=%s{Limited:true};s.stack[0].pc=-1;return }", c.name)
		c.line("s.depth++")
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
		c.line("resume%d:", pc)
	}
	for _, name := range fields {
		c.line("%s=s.stack[s.depth].%s", name, name)
	}
}

func (c *compiler) emitReturn(x *ssa.Return) {
	if x.Parent() == c.functions[0] {
		c.line("*s=%s{};s.stack[0].pc=-1;return", c.name)
		return
	}
	// A popped frame must not distinguish otherwise identical snapshots.
	c.line("s.stack[s.depth]=%sFrame{}; s.depth--", c.name)
	c.line("switch s.stack[s.depth].pc {")
	for _, call := range c.calls[x.Parent()] {
		c.line("case %d:", c.pc[call])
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
	c.line("default: panic(\"invalid caller\") }")
}
