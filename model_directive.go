package schedtest

import (
	"go/token"
	"go/types"
	"slices"
	"strings"

	"golang.org/x/tools/go/ssa"
)

// directiveParks reports whether the directive that begin starts may run an
// operation at which the program itself would let other actors run first. The
// directive runs as a whole, so it needs the gap before it, see gap.
//
// A directive that may take a lock never gets one. The program would wait for
// the lock there, but a contract does not. Without the gap it runs before
// another actor can take the lock that this one just released, and with it a
// correct program could fail on what that actor has half changed.
func (p *program) directiveParks(begin ssa.CallInstruction) bool {
	block := begin.Block()
	// A snapshot goes on with the next instruction, and any other directive
	// with the first arm of a branch.
	first := block.Instrs[slices.Index(block.Instrs, ssa.Instruction(begin))+1:]
	if branch, ok := block.Instrs[len(block.Instrs)-1].(*ssa.If); ok && branch.Cond == begin.Value() {
		block = block.Succs[0]
		first = block.Instrs
	} else if intrinsic(begin.Common().StaticCallee()) == "contract.begin" {
		return true
	}
	parks, locks := false, false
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
	run = func(code []ssa.Instruction, next []*ssa.BasicBlock) {
		for _, ins := range code {
			if load, ok := ins.(*ssa.UnOp); ok && p.loadParks(load) {
				parks = true
			}
			c, ok := ins.(ssa.CallInstruction)
			if !ok {
				continue
			}
			if ins.Parent() == begin.Parent() {
				switch intrinsic(c.Common().StaticCallee()) {
				case "contract.check", "contract.end", "contract.snapshotEnd":
					return
				}
				if _, ok := ins.(*ssa.Defer); ok {
					continue // registers an ensures, whose check starts on its own
				}
			}
			// A sync.Locker keeps a *sync.Mutex without a dispatch table.
			if m := c.Common().Method; m != nil && (m.Name() == "Lock" || m.Name() == "RLock") {
				locks = true
			}
			for _, fn := range p.targets(c.Common()) {
				switch name := intrinsic(fn); {
				case name == "sync.Mutex.Lock", name == "sync.RWMutex.Lock", name == "sync.RWMutex.RLock":
					locks = true
				case strings.HasPrefix(name, "atomic."), name == "libmodel.yield", name == "sync.Once.Do", strings.Contains(name, ".Try"):
					parks = true
				case name == "":
					visit(fn.Blocks)
				}
			}
		}
		visit(next)
	}
	run(first, block.Succs)
	return parks && !locks
}

// loadParks reports whether the program may stop before load, as memoryGate
// decides for the address that it reads.
func (p *program) loadParks(load *ssa.UnOp) bool {
	if !p.sharedMemory || load.Op != token.MUL || libraryStep(load.Parent()) {
		return false
	}
	if g, ok := load.X.(*ssa.Global); ok {
		return slices.ContainsFunc(p.globals, func(init initializer) bool { return init.global == g && init.mutable })
	}
	addr := load.X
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
	var fns []*ssa.Function
	if _, ok := c.Value.(*ssa.Builtin); ok {
		return nil
	}
	if fn := c.StaticCallee(); fn != nil {
		if impl := p.replacements[fn]; impl != nil {
			fn = impl
		}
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
