package schedtest

import (
	"go/types"
	"slices"
	"strings"

	"golang.org/x/tools/go/ssa"
)

// directiveParks reports whether the directive that begin starts may run an
// operation at which the program itself would let other actors run first. The
// directive runs as a whole, so it needs the gap before it, see gap.
//
// Lock and RLock do not count. They do nothing in a contract, which would
// read what another actor is about to change where the program waits for it.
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
	seen := map[*ssa.BasicBlock]bool{}
	var visit func(*ssa.BasicBlock) bool
	var run func([]ssa.Instruction, []*ssa.BasicBlock) bool
	call := func(c ssa.CallInstruction) bool {
		return slices.ContainsFunc(p.targets(c.Common()), func(fn *ssa.Function) bool {
			switch name := intrinsic(fn); {
			case strings.HasPrefix(name, "atomic."), name == "libmodel.yield", name == "sync.Once.Do", strings.Contains(name, ".Try"):
				return true
			case name != "":
				return false
			}
			return slices.ContainsFunc(fn.Blocks, visit)
		})
	}
	visit = func(b *ssa.BasicBlock) bool {
		if seen[b] {
			return false
		}
		seen[b] = true
		return run(b.Instrs, b.Succs)
	}
	run = func(code []ssa.Instruction, next []*ssa.BasicBlock) bool {
		for _, ins := range code {
			c, ok := ins.(ssa.CallInstruction)
			if !ok {
				continue
			}
			if ins.Parent() == begin.Parent() {
				switch intrinsic(c.Common().StaticCallee()) {
				case "contract.check", "contract.end", "contract.snapshotEnd":
					return false
				}
				if _, ok := ins.(*ssa.Defer); ok {
					continue // registers an ensures, whose check starts on its own
				}
			}
			if call(c) {
				return true
			}
		}
		return slices.ContainsFunc(next, visit)
	}
	return run(first, block.Succs)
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
