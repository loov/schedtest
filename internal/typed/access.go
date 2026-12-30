package typed

import (
	"go/token"
	"slices"
	"strconv"
	"strings"

	link "github.com/loov/schedtest/internal/compiler"
	"golang.org/x/tools/go/ssa"
)

// The journal tracks the shared record as one part. A read-only
// transition can reuse its ID. Include all reads in the reduction
// mask, including reads by checks after the transition.
func (c *compiler) emitAccess(src *link.Source) {
	src.Line("access:=func(s *@worldSSA,id int)@st.Access{")
	if len(c.ops) > 0 || len(c.channels) > 0 {
		src.Line("return @st.Access{Read:1,Write:1}}")
		return
	}
	if len(c.shared) == 0 {
		src.Line("return @st.Access{}}")
		return
	}
	var readOnly []string
	if !slices.ContainsFunc(c.entries, func(e entry) bool { return c.mayWrite(c.code(e.fn.Blocks[0])[0], false) }) {
		readOnly = append(readOnly, "0")
	}
	for _, g := range c.offers {
		if !c.mayWrite(g.ins, true) {
			readOnly = append(readOnly, strconv.Itoa(g.pc))
		}
	}
	if len(readOnly) > 0 {
		src.Line("switch s.Actors[id].pc{case %s:return @st.Access{Read:1}}", strings.Join(readOnly, ","))
	}
	src.Line("return @st.Access{Read:1,Write:1}}")
}

// Follow execution from the entry or the resumed instruction up to
// the next gate. A return may resume any caller. Revisiting a gate in
// a loop always stops, even when it started this traversal.
func (c *compiler) mayWrite(first ssa.Instruction, resume bool) bool {
	seen := map[ssa.Instruction]bool{}
	var walk func([]ssa.Instruction) bool
	walk = func(code []ssa.Instruction) bool {
		for _, ins := range code {
			if seen[ins] || c.gates[ins] && !(resume && ins == first) {
				return false
			}
			seen[ins] = true
			if c.omit[ins] {
				continue
			}
			switch x := ins.(type) {
			case *ssa.DebugRef, *ssa.Phi, *ssa.Extract, *ssa.MakeInterface, *ssa.FieldAddr, *ssa.Convert, *ssa.Alloc, *ssa.Defer:
			case *ssa.BinOp:
				if !plainBinary(x) {
					return true
				}
			case *ssa.UnOp:
				switch x.Op {
				case token.MUL, token.NOT, token.SUB, token.XOR:
				default:
					return true
				}
			case *ssa.Store:
				if _, local := x.Addr.(*ssa.Alloc); !local {
					return true
				}
			case *ssa.Jump, *ssa.If:
				for _, next := range x.Block().Succs {
					if walk(c.code(next)) {
						return true
					}
				}
			case *ssa.Return:
				for _, call := range c.calls[x.Parent()] {
					body := c.containing(call)
					if walk(body[slices.Index(body, ssa.Instruction(call))+1:]) {
						return true
					}
				}
			case *ssa.Call:
				if _, ok := c.direct[x]; ok {
					continue
				}
				fn := x.Call.StaticCallee()
				if fn != nil {
					switch fn.Object() {
					case c.step, c.choose, c.index:
						continue
					}
					if c.pc[x] != 0 && !c.gates[x] {
						return walk(c.code(fn.Blocks[0]))
					}
				}
				return true
			default:
				return true
			}
		}
		return false
	}
	body := c.containing(first)
	return walk(body[slices.Index(body, first):])
}
