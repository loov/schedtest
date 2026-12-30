package compiler

import (
	"go/constant"
	"go/types"
	"math"

	"golang.org/x/tools/go/ssa"
)

type waitOp struct {
	field int
	done  bool
}

// Count only nonnegative additions during setup. In particular, once
// Wait can pass, no actor can raise the counter again.
func (s *setup) addWaitGroup(call *ssa.Call) bool {
	args := call.Call.Args
	if len(args) != 2 {
		return false
	}
	id, ok := s.fields[args[0]]
	if !ok || !isWaitGroup(s.types[id]) || !method(call, args[0], "Add") {
		return false
	}
	n, ok := staticIndex(args[1])
	prev, known := staticIndex(s.initial(scalarCell{field: id}, types.Typ[types.Int32]))
	if !ok || !known || n > math.MaxInt32-prev {
		fail(s.root, call, "need a constant nonnegative WaitGroup addition within int32")
	}
	s.initialize(setupView{field: id}, ssa.NewConst(constant.MakeInt64(int64(prev+n)), types.Typ[types.Int32]))
	return true
}

// Charge each Done site once per possible actor, even on exclusive
// branches. checkLoops rejects repeated calls. Count a defer at its
// registration, before expansion duplicates it at the exits.
func (e *emitter) planWaitGroups(b *body) {
	if len(e.waitBudget) == 0 {
		return
	}
	b.wait = map[ssa.Instruction]*waitOp{}
	for _, ins := range b.code {
		if x, ok := ins.(*ssa.Call); ok && b.results[x] != nil {
			continue
		}
		for _, arg := range ins.Operands(nil) {
			v := *arg
			id, captured := b.captures[v]
			remaining, group := e.waitBudget[id]
			if !captured || !group {
				continue
			}
			call, ok := ins.(ssa.CallInstruction)
			if !ok || b.end == 0 {
				fail(b.fn, ins, "need a direct actor WaitGroup operation")
			}
			_, direct := call.(*ssa.Call)
			_, deferred := call.(*ssa.Defer)
			op := &waitOp{field: id}
			switch {
			case direct && method(call, v, "Wait"):
			case (direct || deferred) && method(call, v, "Done"):
				if remaining < b.end-b.first {
					fail(b.fn, ins, "WaitGroup Done can exceed the initial count")
				}
				e.waitBudget[id] = remaining - (b.end - b.first)
				op.done = true
			default:
				fail(b.fn, ins, "need Wait or Done on a setup WaitGroup")
			}
			b.wait[ins] = op
		}
	}
}

// Inspect the gate and counter after replay. A Wait can be ready or
// already past the gate, and Done can run after the waiter parked.
func (e *emitter) bindWaitGroupHistory() {
	if len(e.waitBudget) == 0 {
		return
	}
	e.line("@st.BindWaitGroupHistory(&m,func(s *@worldSSA,id int)(string,int32){")
	e.byGroup("id", func(b *body) {
		e.line("switch s.%s.PC{", b.actorFrame())
		for _, g := range b.gates[1:] {
			if op := b.wait[g.at]; op != nil && !op.done {
				e.line(`case %d:return "W%d",s.W%d`, g.pc, op.field, op.field)
			}
		}
		e.line("}")
	})
	e.line(`return "",0})`)
}
