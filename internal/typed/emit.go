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
			if _, debug := ins.(*ssa.DebugRef); debug {
				continue
			}
			if v, ok := ins.(ssa.Value); ok {
				delete(live, v)
			}
			if call, ok := ins.(*ssa.Call); ok {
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

func (c *compiler) expr(v ssa.Value) string {
	if k, ok := v.(*ssa.Const); ok {
		return k.Value.ExactString()
	}
	return c.vars[v]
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
	var src strings.Builder
	line := func(format string, args ...any) { fmt.Fprintf(&src, format+"\n", args...) }
	frame := c.name + "Frame"
	line("type %s struct{ pc int", frame)
	for _, v := range c.values {
		if saved[v] {
			line("%s %s", c.vars[v], types.Unalias(v.Type()))
		}
	}
	line("}")
	line("type %s struct{ stack [%d]%s; depth int; Fault string; Limited bool }", c.name, c.depth+1, frame)
	line("func (s *%s) Offer()(string,int){ switch s.stack[s.depth].pc {", c.name)
	for _, g := range c.offers {
		line("case %d: return %q,%d", g.pc, g.label, g.count)
	}
	line("}; return \"\",0 }")
	line("func (s *%s) Resume(variant int){", c.name)
	for _, v := range c.values {
		line("var %s %s", c.vars[v], types.Unalias(v.Type()))
	}
	line("switch s.stack[s.depth].pc {")
	for _, g := range c.offers {
		line("case %d: goto resume%d", g.pc, g.pc)
	}
	line("default: panic(\"invalid continuation\") }")
	line("resume0: goto block0")
	for _, fn := range c.functions {
		for _, b := range fn.Blocks {
			line("block%d:", c.blocks[b])
			for _, ins := range b.Instrs {
				switch x := ins.(type) {
				case *ssa.DebugRef, *ssa.MakeInterface:
				case *ssa.BinOp:
					line("%s = %s %s %s", c.vars[x], c.expr(x.X), x.Op, c.expr(x.Y))
				case *ssa.If:
					line("if %s {goto block%d};goto block%d", c.expr(x.Cond), c.blocks[b.Succs[0]], c.blocks[b.Succs[1]])
				case *ssa.Jump:
					line("goto block%d", c.blocks[b.Succs[0]])
				case *ssa.Panic:
					msg, _ := literal(x.X.(*ssa.MakeInterface).X)
					pos := fn.Prog.Fset.Position(x.Pos())
					line("*s=%s{Fault:%q,stack:[%d]%s{{pc:-1}}};return", c.name, fmt.Sprintf("%s:%d %s: panic: %s", filepath.Base(pos.Filename), pos.Line, fn.Name(), msg), c.depth+1, frame)
				case *ssa.Call:
					pc := c.pc[x]
					line("s.stack[s.depth]=%s{pc:%d,", frame, pc)
					for _, v := range c.values {
						if after[x][v] {
							line("%s:%s,", c.vars[v], c.vars[v])
						}
					}
					line("}")
					target := x.Call.StaticCallee()
					switch target.Object() {
					case c.step, c.choose:
						line("return")
						line("resume%d:", pc)
						if target.Object() == c.step {
							line("%s=true", c.vars[x])
						} else {
							line("%s=variant", c.vars[x])
						}
					default:
						line("if s.depth == len(s.stack)-1 { *s=%s{Limited:true};s.stack[0].pc=-1;return }", c.name)
						line("s.depth++")
						var lhs, rhs []string
						for j, p := range target.Params[1:] {
							lhs = append(lhs, c.vars[p])
							rhs = append(rhs, c.expr(x.Call.Args[j+1]))
						}
						if len(lhs) > 0 {
							line("%s=%s", strings.Join(lhs, ","), strings.Join(rhs, ","))
						}
						line("goto block%d", c.blocks[target.Blocks[0]])
						line("resume%d:", pc)
					}
					for _, v := range c.values {
						if after[x][v] {
							line("%s=s.stack[s.depth].%s", c.vars[v], c.vars[v])
						}
					}
				case *ssa.Return:
					if fn == c.functions[0] {
						line("*s=%s{};s.stack[0].pc=-1;return", c.name)
						continue
					}
					line("s.stack[s.depth]=%s{}; s.depth--", frame)
					line("switch s.stack[s.depth].pc {")
					for _, call := range c.calls[fn] {
						line("case %d: %s=%s;goto resume%d", c.pc[call], c.vars[call], c.expr(x.Results[0]), c.pc[call])
					}
					line("default: panic(\"invalid caller\") }")
				}
			}
		}
	}
	line("}")
	return format.Source([]byte(src.String()))
}
