package ssac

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
	partial   map[ssa.Value]bool // unrolled sum feeding only the next addition
	rows      uint64
}

type lanePosition struct{ slot, row int }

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
		partial:   map[ssa.Value]bool{},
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

// Reduction needs to see conflicts with the owning worker. The journal
// already tracks the actor frame, so these bits belong only to Access.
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
			if _, only := onlyUser(add).(*ssa.BinOp); !only && !b.observer.partial[add] {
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
