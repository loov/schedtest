package ssac

import (
	"go/constant"
	"go/types"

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
			const reason = "need a nonempty private literal of constant choice names"
			stores := literalArgs(v, call, call, omit, reason)
			if len(stores) == 0 {
				fail(call.Parent(), call, reason)
			}
			names := make([]string, len(stores))
			for i, store := range stores {
				c, ok := store.Val.(*ssa.Const)
				if !ok || c.Value == nil || c.Value.Kind() != constant.String {
					fail(call.Parent(), call, reason)
				}
				names[i] = constant.StringVal(c.Value)
			}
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

// Script resolution needs names only at a suspended named choice.
// Neither labels nor variant counts uniquely identify that call.
func (e *emitter) bindChoices() {
	n := 0
	for _, b := range e.groups {
		for _, g := range b.gates {
			if len(g.options) != 0 {
				if n == 0 {
					e.line("optionsSSA:=[...][]string{")
				}
				e.line("%#v,", g.options)
				n++
			}
		}
	}
	if n == 0 {
		return
	}
	e.line("}")
	e.line("st.BindSSAChoices(&m,func(s worldSSA,id int)[]string{")
	n = 0
	e.byGroup("id", func(b *body) {
		if len(b.named) == 0 {
			return
		}
		e.line("switch s.%s.PC{", b.actorFrame())
		for _, g := range b.gates {
			if len(g.options) != 0 {
				e.line("case %d:return optionsSSA[%d]", g.pc, n)
				n++
			}
		}
		e.line("}")
	})
	e.line("return nil})")
}
