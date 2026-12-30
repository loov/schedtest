package compiler

import (
	"go/constant"
	"go/types"
	"slices"

	"golang.org/x/tools/go/ssa"
)

// Recover private literals before expanding calls. A helper's cloned
// instructions no longer have usable referrers. Keep the original view
// as the key for all invocations of the helper, but give each suspended
// call its own PC as usual.
func (b *body) choiceLiterals(blocks []*ssa.BasicBlock) map[ssa.Instruction]bool {
	if b.end == 0 || len(b.fn.Params) != 1 {
		return nil
	}
	var omit map[ssa.Instruction]bool
	for _, block := range blocks {
	calls:
		for _, ins := range block.Instrs {
			call, ok := ins.(*ssa.Call)
			if !ok || len(call.Call.Args) != 3 {
				continue
			}
			receiver := call.Call.Args[0]
			if !types.Identical(receiver.Type(), b.fn.Params[0].Type()) || !method(call, receiver, "ChooseNamed") {
				continue
			}
			if omit == nil {
				omit = make(map[ssa.Instruction]bool)
			}
			v := call.Call.Args[2]
			view, stores := LiteralArgs(v, call)
			if len(stores) == 0 {
				continue
			}
			names := make([]string, len(stores))
			for i, store := range stores {
				c, ok := store.Val.(*ssa.Const)
				if !ok || c.Value == nil || c.Value.Kind() != constant.String {
					continue calls
				}
				names[i] = constant.StringVal(c.Value)
			}
			OmitLiteral(view, stores, omit)
			if b.named == nil {
				b.named = make(map[ssa.Value][]string)
			}
			b.named[v] = names
		}
	}
	return omit
}

func (b *body) choiceBound(c *ssa.Call) int {
	if b.actorMethod(c, "Choose") {
		return count(b.fn, c, c.Call.Args[2])
	}
	if b.actorMethod(c, "ChooseNamed") {
		return len(b.named[c.Call.Args[2]])
	}
	return 0
}

// A dynamic table belongs to the suspended call even when the actor
// never uses it again. Keep its evaluated slice and backing in the
// ordinary live registers so each saved state resolves its own names.
func (e *emitter) planChoice(b *body, l *layout, g *gate, call *ssa.Call) {
	v := call.Call.Args[2]
	g.options = b.named[v]
	g.variants = len(g.options)
	if g.variants != 0 {
		return
	}
	r := l.refs[v]
	if len(r.slots) == 0 || r.length > 256 || e.movable(r) || b.own != nil || b.stack != nil {
		fail(b.fn, call, "need a bounded choice table with fixed backing slots")
	}
	budget := 32
	tables := []ssa.Value{v}
	if phi, ok := v.(*ssa.Phi); ok {
		tables = phi.Edges
	}
	for _, table := range tables {
		if e.minLength(b, table, &budget) < 1 {
			fail(b.fn, call, "need a nonempty choice table")
		}
	}
	b.live[call][v] = true
	g.table = v
}

func (b *body) optionRegister(g gate) string {
	name := "s." + b.actorFrame() + "."
	i := slices.Index(g.live, g.table)
	if i < 0 {
		fail(b.fn, g.at, "missing suspended choice table")
	}
	if g.slots[i] == nil {
		name += "Caller."
	}
	return name + b.names[g.table]
}

func (e *emitter) emitChoiceTable(b *body, g gate) {
	e.line("case %d: v:=%s; switch v.addr.base{", g.pc, b.optionRegister(g))
	for _, id := range b.layout.refs[g.table].slots {
		a := b.layout.array(id)
		if id >= b.layout.shared {
			a = "s." + b.actorFrame() + "." + a
		}
		e.line("case %d:return %s[v.addr.off:v.addr.off+v.n]", id, a)
	}
	e.line(`default: panic("invalid saved choice backing")}`)
}

// Script resolution needs names only at a suspended named choice.
// Neither labels nor variant counts uniquely identify that call.
func (e *emitter) bindChoices() {
	dynamic := false
	n := 0
	for _, b := range e.groups {
		for _, g := range b.gates {
			if g.table != nil {
				dynamic = true
			} else if len(g.options) != 0 {
				if n == 0 {
					e.line("@optionsSSA:=[...][]string{")
				}
				e.line("%#v,", g.options)
				n++
			}
		}
	}
	if n > 0 {
		e.line("}")
	} else if !dynamic {
		return
	}
	e.line("@st.BindChoices(&m,func(s @worldSSA,id int)[]string{")
	n = 0
	e.byGroup("id", func(b *body) {
		if len(b.named) == 0 && !dynamic {
			return
		}
		e.line("switch s.%s.PC{", b.actorFrame())
		for _, g := range b.gates {
			if g.table != nil {
				e.emitChoiceTable(b, g)
			} else if len(g.options) != 0 {
				e.line("case %d:return @optionsSSA[%d]", g.pc, n)
				n++
			}
		}
		e.line("}")
	})
	e.line("return nil})")
}
