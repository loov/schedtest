package schedtest

import (
	"go/token"
	"go/types"
	"slices"

	"golang.org/x/tools/go/ssa"
)

// directiveParks reports whether the directive that begin starts may run an
// operation at which the program itself would let other actors run first. The
// directive runs as a whole, so it needs the gap before it, see gap. locks
// reports whether it may take a lock, see waitLock.
func (p *program) directiveParks(begin ssa.CallInstruction) (parks, locks bool) {
	block := begin.Block()
	// A snapshot goes on with the next instruction, and any other directive
	// with the first arm of a branch.
	first := block.Instrs[slices.Index(block.Instrs, ssa.Instruction(begin))+1:]
	if branch, ok := block.Instrs[len(block.Instrs)-1].(*ssa.If); ok && branch.Cond == begin.Value() {
		block = block.Succs[0]
		first = block.Instrs
	} else if intrinsic(begin.Common().StaticCallee()) == "contract.begin" {
		return true, false
	}
	seen := map[*ssa.BasicBlock]bool{}
	var run func([]ssa.Instruction, []*ssa.BasicBlock)
	visit := func(blocks []*ssa.BasicBlock) {
		for _, b := range blocks {
			if !seen[b] {
				seen[b] = true
				run(b.Instrs, b.Succs)
			}
		}
	}
	call := func(fn *ssa.Function) {
		if len(fn.Blocks) > 0 {
			visit(fn.Blocks[:1])
		}
	}
	run = func(code []ssa.Instruction, next []*ssa.BasicBlock) {
		for _, ins := range code {
			if p.memoryParks(ins) {
				parks = true
			}
			c, ok := ins.(ssa.CallInstruction)
			if !ok {
				continue
			}
			for _, fn := range p.targets(c.Common()) {
				switch name := intrinsic(fn); {
				case name == "contract.check", name == "contract.end", name == "contract.snapshotEnd":
					return
				case name == "contract.begin", name == "contract.snapshotBegin":
					// A contract leaves out the ones in what it calls.
					run(afterDirective(c))
					return
				case name == "sync.Mutex.Lock", name == "sync.RWMutex.Lock", name == "sync.RWMutex.RLock":
					parks, locks = true, true
				case p.errorModels[name] != nil:
					call(p.errorModels[name])
				case name == "":
					call(fn)
				case intrinsicUses(name)&quiet == 0:
					parks = true
				}
			}
		}
		visit(next)
	}
	run(first, block.Succs)
	return parks, locks
}

// directivesLock reports whether a directive of the program may take a lock.
func (p *program) directivesLock() bool {
	for _, fn := range p.functions {
		for _, block := range fn.Blocks {
			for _, ins := range block.Instrs {
				if c, ok := ins.(*ssa.Call); ok && startsDirective(operationName(&c.Call)) {
					if _, locks := p.directiveParks(c); locks {
						return true
					}
				}
			}
		}
	}
	return false
}

func startsDirective(name string) bool {
	return name == "contract.begin" || name == "contract.snapshotBegin"
}

// afterDirective returns the code that runs when begin is in the code of
// another contract: the rest of a block and the blocks after it.
func afterDirective(begin ssa.CallInstruction) ([]ssa.Instruction, []*ssa.BasicBlock) {
	if intrinsic(begin.Common().StaticCallee()) == "contract.begin" {
		block := begin.Block()
		branch, ok := block.Instrs[len(block.Instrs)-1].(*ssa.If)
		if !ok || branch.Cond != begin.Value() {
			panic(limitation("internal error: contract without a branch"))
		}
		return nil, block.Succs[1:]
	}
	n := begin.Common().Args[0].(*ssa.Const).Int64()
	for _, block := range begin.Parent().Blocks {
		for i, ins := range block.Instrs {
			if c, ok := ins.(*ssa.Call); ok && intrinsic(c.Call.StaticCallee()) == "contract.snapshotEnd" && c.Call.Args[0].(*ssa.Const).Int64() == n {
				return block.Instrs[i+1:], block.Succs
			}
		}
	}
	panic(limitation("internal error: snapshot without an end"))
}

// memoryParks reports whether the program may stop before ins, as memoryGate
// decides for the address of a load or a store.
func (p *program) memoryParks(ins ssa.Instruction) bool {
	if !p.sharedMemory || libraryStep(ins.Parent()) {
		return false
	}
	var addr ssa.Value
	switch ins := ins.(type) {
	case *ssa.UnOp:
		if ins.Op != token.MUL {
			return false
		}
		addr = ins.X
	case *ssa.Store:
		addr = ins.Addr
	default:
		return false
	}
	if g, ok := addr.(*ssa.Global); ok {
		return slices.ContainsFunc(p.globals, func(init initializer) bool { return init.global == g && init.mutable })
	}
	for {
		switch x := addr.(type) {
		case *ssa.FieldAddr:
			addr = x.X
			continue
		case *ssa.IndexAddr:
			if _, ok := x.X.Type().Underlying().(*types.Pointer); ok {
				addr = x.X
				continue
			}
		case *ssa.Alloc:
			return x.Heap
		}
		return true
	}
}

// targets returns the functions of the program and the modeled ones that c can
// call. Without a static callee, these are all the ones that fit.
func (p *program) targets(c *ssa.CallCommon) []*ssa.Function {
	fns := p.callees(c)
	for i, fn := range fns {
		if impl := p.replacements[fn]; impl != nil {
			fns[i] = impl
		}
	}
	return fns
}

// callees is targets before ModelConfig.Replace.
func (p *program) callees(c *ssa.CallCommon) []*ssa.Function {
	var fns []*ssa.Function
	if _, ok := c.Value.(*ssa.Builtin); ok {
		return nil
	}
	if fn := c.StaticCallee(); fn != nil {
		return []*ssa.Function{fn}
	}
	if c.IsInvoke() {
		iface := c.Value.Type().Underlying().(*types.Interface)
		for _, d := range p.tables {
			if fn := d.methods[c.Method.Id()]; fn != nil && types.Implements(d.typ, iface) {
				fns = append(fns, fn)
			}
		}
		return fns
	}
	sig := c.Signature()
	for _, fn := range p.functions {
		if types.Identical(types.NewSignatureType(nil, nil, nil, fn.Signature.Params(), fn.Signature.Results(), fn.Signature.Variadic()), sig) {
			fns = append(fns, fn)
		}
	}
	return fns
}
