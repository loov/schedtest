package compiler

import (
	"go/token"

	"golang.org/x/tools/go/ssa"
)

// Nonworkers may read a fixed position in an explicit scalar column.
// Keep the slice as an inliner binding, never as a runtime descriptor.
// Workers own the only copy of each element, including across pauses.
type laneObserver struct {
	columns   map[ssa.Value]int
	addresses map[ssa.Value]lanePosition
	peer      map[ssa.Value]int
	peerWrite bool
	rows      uint64
}

type lanePosition struct{ slot, row int }

// With two workers a swap preserves both the own and the opposite
// subscript. The caller validates every use of the resulting address
// just as it does for a worker's own element.
func (l *laneGroup) peerIndex(x *ssa.IndexAddr, index map[ssa.Value]bool, omit func(*ssa.BinOp)) bool {
	if l.inferred || l.n != 2 {
		return false
	}
	sub, ok := x.Index.(*ssa.BinOp)
	if !ok {
		return false
	}
	// A compound assignment can calculate the address twice, once
	// to read and once to write. Both must consume it as an index.
	for _, use := range *sub.Referrers() {
		if _, debug := use.(*ssa.DebugRef); debug {
			continue
		}
		if addr, ok := use.(*ssa.IndexAddr); !ok || addr.Index != sub {
			return false
		}
	}
	switch {
	case sub.Op == token.SUB && laneConstant(sub.X, 1) && index[sub.Y]:
	case sub.Op == token.XOR && index[sub.X] && laneConstant(sub.Y, 1):
	case sub.Op == token.REM && afterIndex(sub.X, index) && laneConstant(sub.Y, 2):
		add := sub.X.(*ssa.BinOp)
		if onlyUser(add) != sub {
			return false
		}
		omit(add)
	default:
		return false
	}
	omit(sub)
	return true
}

func (l *laneGroup) bindPeer(x *ssa.IndexAddr, id int) {
	l.observed = true
	if l.workers.observer.peer == nil {
		l.workers.observer.peer = map[ssa.Value]int{}
	}
	l.workers.observer.peer[x] = id
}

func (s *setup) bindLaneObserver(b *body, cols map[int]lanePosition) {
	l := s.lanes
	slots := map[*viewCell]int{}
	if !l.inferred {
		for _, r := range l.workers.views {
			if s.arrays[r.field] == nil {
				slots[r] = cols[r.field].slot
			}
		}
	}
	b.observer = laneObserver{
		columns:   map[ssa.Value]int{},
		addresses: map[ssa.Value]lanePosition{},
	}
	l.observed = true
	for free, r := range b.views {
		slot, ok := slots[r]
		if !ok {
			fail(s.root, l.at, "need the workers' scalar lane slice")
		}
		for _, use := range *free.Referrers() {
			if _, debug := use.(*ssa.DebugRef); debug {
				continue
			}
			load, ok := use.(*ssa.UnOp)
			if !ok || load.Op != token.MUL {
				fail(b.fn, use, "cannot change observed lane slice")
			}
			b.observer.columns[load] = slot
			b.omit[load] = true
		}
	}
	b.views = nil
}

// Check the substituted operands. The same helper may be expanded
// several times with different columns or constant positions.
func (p *expansion) observeLane(x *ssa.IndexAddr, slot int) {
	row, ok := staticIndex(x.Index)
	load, read := onlyUser(x).(*ssa.UnOp)
	if !ok || row >= p.e.lanes.n || !read || load.Op != token.MUL {
		fail(p.fn, x, "need a read at a constant lane position")
	}
	p.observer.addresses[x] = lanePosition{slot, row}
	p.observer.rows |= 1 << row
	p.elided[p.block]++
}

// The model pins a pair while a suspended worker keeps the opposite
// address or index. Packed rows need neither register at run time, so
// recover that information from the operands live at each pause.
func (b *body) pinnedPeers() []int {
	if len(b.observer.peer) == 0 {
		return nil
	}
	// Use the original worker before lane folding erased the address
	// definitions. Otherwise the next iteration's load can make an
	// already consumed address appear live around a loop back edge.
	worker := body{blocks: b.fn.Blocks, comm: b.comm}
	worker.computeLive(true) // SSA block order is arbitrary
	var pcs []int
	for _, g := range b.gates[1:] {
		at := g.at
		for b.scope[at] != nil {
			at = b.scope[at]
		}
		live := worker.live[at]
		for v := range b.observer.peer {
			x := v.(*ssa.IndexAddr)
			if live[x] || live[x.Index] {
				pcs = append(pcs, g.pc)
				break
			}
		}
	}
	return pcs
}

// Reduction needs to see conflicts with the owning worker. With peer
// stores the journal also uses the two bits after the world fields.
func (e *emitter) laneAccess() {
	l := e.lanes
	if l == nil || !l.observed {
		return
	}
	if len(e.types)+l.n > 64 {
		e.line("a.Unknown=true")
		return
	}
	e.byGroup("id", func(b *body) {
		if b == l.workers {
			e.line("a.Write|=uint64(1)<<uint(id-%d+%d)", l.first, len(e.types))
			if len(b.observer.peer) != 0 {
				e.line("a.Read|=uint64(1)<<uint(%d-id+%d)", l.first+1, len(e.types))
			}
		} else if b.observer.rows != 0 {
			e.line("a.Read|=%d", b.observer.rows<<len(e.types))
		}
	})
}

// An integer sum cannot distinguish a permutation if it consumes every
// row of one column exactly once. Require one uninterrupted expression
// so no pause can expose a partial result or change a remaining input.
func (b *body) sumsLanes(n int) bool {
	if b.observer.rows == 0 {
		return true
	}
	for _, block := range b.blocks {
		var rows uint64
		var slot int
		parts := map[ssa.Value]bool{}
		for _, ins := range block.Instrs {
			if _, ordered := ins.(*laneRead); ordered {
				return false
			}
			load, ok := ins.(*ssa.UnOp)
			if ok && load.Op == token.MUL {
				if pos, seen := b.observer.addresses[load.X]; seen {
					bit := uint64(1) << pos.row
					if rows&bit != 0 || rows != 0 && pos.slot != slot {
						return false
					}
					rows |= bit
					slot = pos.slot
					parts[load] = true
					if _, only := onlyUser(load).(*ssa.BinOp); !only {
						return false
					}
					continue
				}
			}
			if rows == 0 {
				continue
			}
			add, ok := ins.(*ssa.BinOp)
			if !ok || add.Op != token.ADD || !wordType(add.Type()) || add.X == add.Y || !parts[add.X] || !parts[add.Y] {
				return false
			}
			delete(parts, add.X)
			delete(parts, add.Y)
			if rows == uint64(1)<<n-1 && len(parts) == 0 {
				rows = 0
				continue
			}
			if _, only := onlyUser(add).(*ssa.BinOp); !only {
				return false
			}
			parts[add] = true
		}
		if rows != 0 {
			return false
		}
	}
	return true
}
