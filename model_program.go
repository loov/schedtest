package schedtest

import "golang.org/x/tools/go/ssa"

// The generated table determines which blocks exist. Reference execution
// disables fast operations, and crosscheck may add shared memory stops to
// a graph originally analyzed for ordinary scheduling.
type programKey struct {
	blocks            *compiledBlocks
	reference, shared bool
}

// A compiledProgram is immutable once published. In particular it contains
// no addresses, interned values or saved registers from a machine.
type compiledProgram struct {
	analysis
	compiledBlocks *compiledBlocks
	reference      bool
	funcs          map[*ssa.Function]*functionCode
	code           []functionCode
	deferred       []deferredOperation
	registers      int
}

// The input arena is only needed while assembling the operations.
type programBuilder struct {
	*compiledProgram
	inputs arena[registerInput]
}

func (g *managedGraph) program(key programKey) *compiledProgram {
	program, _ := g.programs.get(key, func() (*compiledProgram, error) {
		p := &compiledProgram{
			analysis:       g.analysis,
			compiledBlocks: key.blocks,
			reference:      key.reference,
			funcs:          make(map[*ssa.Function]*functionCode, len(g.analysis.functions)),
			code:           make([]functionCode, len(g.analysis.functions)),
		}
		if key.shared {
			p.sharedMemory, p.guarded, p.uncached = true, true, true
		}
		p.holders = p.holders || p.directivesLock()
		// Bind the entire graph before running any initializer or setup. A
		// missing block must also fail the reference and full-copy paths.
		b := programBuilder{compiledProgram: p}
		for i, fn := range p.functions {
			f := &p.code[i]
			f.id = int64(i)
			f.functionLayout = b.layout(fn)
			b.bindFunction(f)
			p.funcs[fn] = f
			if !p.reference {
				p.registers += len(f.code)
			}
		}
		return p, nil
	})
	return program
}

func (p *compiledProgram) newFunctions() []function {
	list := make([]function, len(p.code))
	keep := make([]*registerLayout, p.registers)
	for i := range list {
		f := &list[i]
		f.functionCode = &p.code[i]
		if !p.reference {
			n := len(f.code)
			f.keep, keep = keep[:n:n], keep[n:]
		}
	}
	return list
}
