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
	b.observer = laneObserver{columns: map[ssa.Value]int{}, addresses: map[ssa.Value]lanePosition{}}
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
