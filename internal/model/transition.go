package model

import "github.com/loov/schedtest/internal/scheduler"

// An actor often repeats the same operation across combinations of
// unrelated reader states. Replay its effects only when every heap word
// it touched still has its original value, including write-only words.
type transition struct {
	inputs  []cell
	writes  []cell
	next    thread
	local   bool
	private bool
	effect  [4]laneEffect
}

type cell struct{ addr, value word }
type entryPoint struct {
	frame, now     word
	actor, variant int
	started        bool
}

const flatLimit = 2048

type transitions struct {
	payload int64
	byEntry map[entryPoint][]transition
	touched []word
	marked  [flatLimit / 64]uint64
}

func (c *transitions) touch(addr word) {
	if addr >= flatLimit {
		return
	}
	mask := uint64(1) << (addr % 64)
	if c.marked[addr/64]&mask == 0 {
		c.marked[addr/64] |= mask
		c.touched = append(c.touched, addr)
	}
}

func (t *transition) matches(flat []word) bool {
	for _, cell := range t.inputs {
		if flat[cell.addr] != cell.value {
			return false
		}
	}
	return true
}

func (w *workspace) lookup(src *image, c scheduler.Choice) (*transition, entryPoint) {
	w.record = nil
	var k entryPoint
	if w.cache.byEntry != nil && c.Actor >= 0 && len(src.objects) == src.fixed && len(src.timers) == 0 {
		t := &src.actors[c.Actor]
		k = entryPoint{t.frameID, src.now, c.Actor, c.Variant, t.started}
		choices := w.cache.byEntry[k]
		for i := range choices {
			tr := &choices[i]
			if tr.matches(src.flat) {
				return tr, k
			}
		}
		if len(choices) < 32 && w.cache.payload < 2<<20 {
			w.record = &w.cache
			clear(w.record.marked[:])
			w.record.touched = w.record.touched[:0]
		}
	}
	return nil, k
}

func (tr *transition) apply(dst *image, actor int) {
	dst.actors[actor] = tr.next
	for _, cell := range tr.writes {
		dst.flat[cell.addr] = cell.value
	}
}

// A cached step changes only one thread. Reuse its new IDs if the
// previous shared state and this lane match and all other lanes are
// untouched. The transition lookup still checks every read.
type laneEffect struct {
	shared, lane, nextShared, nextLane word
}

func (w *workspace) step(dst, src *image, c scheduler.Choice, k entryPoint) word {
	if c.Actor >= 0 {
		w.restore(&dst.actors[c.Actor])
	}
	dst.advanceWith(c, w)
	dst.clearScratch()
	// Check before collection. Even a short-lived allocation can use
	// addresses outside the fixed input or change other actors' frames.
	save := w.record != nil && dst.failure == "" && len(dst.objects) == dst.fixed && len(dst.timers) == 0
	layout := dst.seal()
	if save {
		index := c.Actor - dst.indexed.first
		tr := transition{next: dst.actors[c.Actor], local: true, private: index >= 0 && index < dst.indexed.n}
		for _, addr := range w.record.touched {
			tr.inputs = append(tr.inputs, cell{addr, src.flat[addr]})
			if dst.flat[addr] != src.flat[addr] {
				tr.writes = append(tr.writes, cell{addr, dst.flat[addr]})
				inLane := false
				for _, col := range dst.indexed.columns {
					first := col.base + word(index)*col.size
					inLane = inLane || (addr >= first && addr < first+col.size)
					if offset := addr - col.base; offset >= 0 && offset < col.size*word(dst.indexed.n) && int(offset/col.size)+dst.indexed.first != c.Actor {
						tr.local = false
					}
				}
				tr.private = tr.private && inLane
			}
		}
		w.cache.payload += bytesOf(tr.inputs) + bytesOf(tr.writes) + bytesOf([]transition{tr})
		w.cache.byEntry[k] = append(w.cache.byEntry[k], tr)
	}
	return layout
}
