package ssac

import (
	"fmt"
	"go/token"
	"slices"

	"golang.org/x/tools/go/ssa"
)

// A case-dependent branch can change scalar data, but all paths
// must rejoin before the next change to the machine layout.
type branch struct {
	*setup
	start   *ssa.BasicBlock
	prefix  string
	pending map[*ssa.BasicBlock]int
	ready   []*ssa.BasicBlock
	phis    map[*ssa.Phi]*caseValue
	cells   map[scalarCell]*caseValue
	before  []string
}

func (s *setup) branch(start *ssa.BasicBlock) *ssa.BasicBlock {
	at := start.Instrs[len(start.Instrs)-1]
	if s.lanes != nil {
		fail(s.root, at, "lane declarations must finish setup")
	}
	begin := len(s.initCode)
	b := branch{setup: s, start: start, prefix: fmt.Sprintf("S%d_", begin),
		pending: map[*ssa.BasicBlock]int{}, phis: map[*ssa.Phi]*caseValue{}, cells: map[scalarCell]*caseValue{}}
	b.exit(start)
	// Visit each block once, after all incoming edges. When only
	// one destination remains, every arm reaches that continuation.
	for len(b.pending) > 1 {
		if len(b.ready) == 0 {
			fail(s.root, at, "need an acyclic setup branch with a common continuation")
		}
		block := b.ready[0]
		b.ready = b.ready[1:]
		delete(b.pending, block)
		b.label(block)
		s.charge(at, len(block.Instrs))
		for _, ins := range block.Instrs[:len(block.Instrs)-1] {
			b.instruction(ins)
		}
		b.exit(block)
	}
	if len(b.ready) == 1 {
		join := b.ready[0]
		b.label(join)
		// Slots first written on one arm also need their incoming
		// value on paths that bypass the write.
		s.initCode = slices.Insert(s.initCode, begin, b.before...)
		return join
	}
	fail(s.root, at, "missing setup continuation")
	return nil
}

func (b *branch) label(block *ssa.BasicBlock) {
	b.initCode = append(b.initCode, fmt.Sprintf("%s%d:", b.prefix, block.Index))
	for _, ins := range block.Instrs {
		phi, ok := ins.(*ssa.Phi)
		if !ok {
			break
		}
		b.values[phi] = b.phis[phi]
	}
}

func (b *branch) exit(from *ssa.BasicBlock) {
	at := from.Instrs[len(from.Instrs)-1]
	jump := func(to *ssa.BasicBlock) {
		if to.Dominates(from) || !b.start.Dominates(to) {
			fail(b.root, at, "unsupported loop or external edge in setup branch")
		}
		b.pending[to]++
		if b.pending[to] == len(to.Preds) {
			b.ready = append(b.ready, to)
		}
		edge := slices.Index(to.Preds, from)
		for _, ins := range to.Instrs {
			phi, ok := ins.(*ssa.Phi)
			if !ok {
				break
			}
			b.charge(phi, 1)
			if b.phis[phi] == nil {
				b.phis[phi] = b.local(phi, phi.Type())
			}
			src := b.expr(phi, b.value(phi, phi.Edges[edge]))
			b.initCode = append(b.initCode, b.phis[phi].expr+"="+src)
		}
		b.initCode = append(b.initCode, fmt.Sprintf("goto %s%d", b.prefix, to.Index))
	}
	switch x := at.(type) {
	case *ssa.Jump:
		jump(from.Succs[0])
	case *ssa.If:
		b.initCode = append(b.initCode, "if "+b.expr(x, b.value(x, x.Cond))+" {")
		jump(from.Succs[0])
		b.initCode = append(b.initCode, "}")
		jump(from.Succs[1])
	default:
		fail(b.root, at, "setup branch exits before rejoining")
	}
}

func (b *branch) instruction(at ssa.Instruction) {
	switch x := at.(type) {
	case *ssa.Phi, *ssa.DebugRef:
		return
	case *ssa.Store:
		b.store(x)
	case *ssa.UnOp:
		if x.Op == token.MUL && b.boundCells[x.X] == nil {
			// A later store to the same slot must not change this load.
			if !scalar(x.Type()) {
				fail(b.root, x, "need scalar setup load")
			}
			b.specialize(x)
			v := b.local(x, x.Type())
			b.initCode = append(b.initCode, v.expr+"="+b.expr(x, b.values[x]))
			b.values[x] = v
			return
		}
		b.specialize(x)
	case *ssa.BinOp, *ssa.Convert, *ssa.Field, *ssa.FieldAddr, *ssa.Index, *ssa.IndexAddr:
		b.specialize(at)
	case *ssa.Call:
		if fn, ok := x.Call.Value.(*ssa.Function); !ok || !b.leaf(fn) {
			fail(b.root, x, "unsupported call in case-dependent setup branch")
		}
		b.specialize(x)
	default:
		fail(b.root, at, "unsupported instruction in case-dependent setup branch")
	}
}

func (b *branch) store(x *ssa.Store) {
	addr := b.value(x, x.Addr)
	dst, ok := b.views.values[addr]
	if id, field := b.fields[addr]; field && scalar(b.types[id]) {
		dst = setupView{field: id}
	} else if !ok || !dst.element {
		fail(b.root, x, "unknown scalar setup destination")
	}
	key := scalarCell{dst.field, dst.low}
	v := b.cells[key]
	if v == nil {
		v = b.local(x, x.Val.Type())
		b.cells[key] = v
		b.before = append(b.before, v.expr+"="+b.expr(x, b.initial(key, v.typ)))
		b.initialize(dst, v)
	}
	b.initCode = append(b.initCode, v.expr+"="+b.expr(x, b.value(x, x.Val)))
}
