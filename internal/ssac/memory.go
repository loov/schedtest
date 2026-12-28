package ssac

import (
	"go/token"
	"go/types"

	"golang.org/x/tools/go/ssa"
)

// Check the original actor bodies before relying on the expanded
// instructions. Closure cells, aggregate copies and result cells can
// disappear during expansion even though their loads and stores would
// be visible to SharedMemory. Only direct scalar accesses survive this
// check. The expanded code below identifies their actual destinations.
func (e *emitter) memoryBody(fn *ssa.Function, seen map[*ssa.Function]bool) {
	if seen[fn] {
		return
	}
	seen[fn] = true
	for _, block := range fn.Blocks {
		for _, ins := range block.Instrs {
			switch x := ins.(type) {
			case *ssa.DebugRef, *ssa.BinOp, *ssa.Convert, *ssa.If, *ssa.Jump, *ssa.Return, *ssa.Phi, *ssa.MakeInterface, *ssa.Panic, *ssa.RunDefers:
				continue
			case *ssa.Alloc:
				if !x.Heap && scalar(x.Type().(*types.Pointer).Elem()) {
					continue
				}
			case *ssa.UnOp:
				if scalar(x.Type()) && (x.Op == token.MUL || x.Op == token.NOT || x.Op == token.XOR || x.Op == token.SUB) {
					continue
				}
			case *ssa.Store:
				if scalar(x.Val.Type()) {
					continue
				}
			case *ssa.Call, *ssa.Defer:
				call := x.(ssa.CallInstruction).Common()
				target := call.StaticCallee()
				if target != nil && e.intrinsic != nil {
					if e.intrinsic(target) {
						continue
					}
					decl := target
					if origin := target.Origin(); origin != nil {
						decl = origin
					}
					if decl.Pkg == e.root.Pkg && len(target.Blocks) > 0 {
						e.memoryBody(target, seen)
						continue
					}
				}
			}
			fail(fn, ins, "SharedMemory needs direct scalar operations")
		}
	}
}

// A setup scalar has a stable world slot even when accessed through
// several helper parameters. A stack allocation needs no pause. Refuse
// other addresses until we can track their identity across resumes.
func (e *emitter) planMemory() {
	if len(e.root.Params) != 1 || e.lanes != nil || e.frame != nil || e.locks.TryLocks || len(e.initialLocks) != 0 {
		fail(e.root, nil, "SharedMemory needs an ordinary scalar setup")
	}
	for v, id := range e.fields {
		a, ok := v.(*ssa.Alloc)
		t := e.types[id]
		if !ok || !a.Heap || !(scalar(t) || isWaitGroup(t) || isMutex(t)) {
			fail(e.root, nil, "SharedMemory needs captured scalars, Mutex or WaitGroup")
		}
	}
	found := false
	seen := map[*ssa.Function]bool{}
	for _, b := range e.groups {
		e.memoryBody(b.fn, seen)
		b.memory = map[ssa.Instruction]int{}
		for _, ins := range b.code {
			var addr ssa.Value
			switch x := ins.(type) {
			case *ssa.UnOp:
				if x.Op != token.MUL {
					continue
				}
				addr = x.X
			case *ssa.Store:
				addr = x.Addr
			case *ssa.Call, *ssa.Defer:
				if b.mutex[ins] != nil || b.wait[ins] != nil {
					continue
				}
				if c, ok := ins.(*ssa.Call); ok && (b.results[c] != nil || b.index[c] || b.actorMethod(c, "Step") || b.actorMethod(c, "Choose")) {
					continue
				}
				fail(b.fn, ins, "unsupported SharedMemory call")
			default:
				continue
			}
			if a, ok := addr.(*ssa.Alloc); ok && !a.Heap {
				continue
			}
			id, ok := b.captures[addr]
			if !ok || !scalar(e.types[id]) {
				fail(b.fn, ins, "SharedMemory needs a captured scalar address")
			}
			b.memory[ins] = id
			found = true
		}
	}
	if !found {
		fail(e.root, nil, "no captured scalar access for SharedMemory")
	}
}

// Save only the PC during search. The replay callback identifies the
// accessed word even when two writes stored the same value.
func (e *emitter) bindMemoryHistory() {
	e.line("st.BindSSAMemoryHistory(&m,func(s *worldSSA,id int)(int64,string){")
	e.byGroup("id", func(b *body) {
		e.line("switch s.%s.PC{", b.actorFrame())
		for _, g := range b.gates[1:] {
			if field, ok := b.memory[g.at]; ok {
				e.line("case %d:return %d,%q", g.pc, field, g.label)
			}
		}
		e.line("}")
	})
	e.line(`return 0,""})`)
}
