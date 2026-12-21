package schedtest

// transition caches one actor's step across unrelated reader states. Reuse
// requires every touched word to match, even words the actor only wrote.
type transition struct {
	inputs  []cell
	writes  []cell
	next    thread
	local   bool
	private bool
	effect  [4]laneEffect
}

// cell pairs a touched word's address with its value before or after a step.
type cell struct{ addr, value int64 }

// entryPoint identifies a choice by the actor's state and logical time.
type entryPoint struct {
	key            actorKey
	now            int64
	actor, variant int
}

const flatLimit = 2048

// The transition cache stops recording once one entry point has
// transitionsPerEntry variants or all entries hold transitionBytes, so a
// step that reads changing words cannot grow it without bound.
const (
	transitionsPerEntry = 32
	transitionBytes     = 2 << 20
)

// transitions indexes reusable steps and tracks the words touched while
// recording a new one.
type transitions struct {
	payload int64
	byEntry map[entryPoint][]transition
	touched []int64
	marked  [flatLimit / 64]uint64
}

// touch records an address once per step.
func (c *transitions) touch(addr int64) {
	if addr >= flatLimit {
		return
	}
	mask := uint64(1) << (addr % 64)
	if c.marked[addr/64]&mask == 0 {
		c.marked[addr/64] |= mask
		c.touched = append(c.touched, addr)
	}
}

// matches checks that every input word still has its recorded value.
func (t *transition) matches(flat []int64) bool {
	for _, cell := range t.inputs {
		if flat[cell.addr] != cell.value {
			return false
		}
	}
	return true
}

// lookup finds a reusable step or starts recording a cache miss if space
// remains.
func (w *workspace) lookup(src *image, c Choice) (*transition, entryPoint) {
	w.record = nil
	var k entryPoint
	if w.cache.byEntry != nil && c.Actor >= 0 && len(src.objects) == src.fixed && len(src.timers) == 0 {
		t := &src.actors[c.Actor]
		k = entryPoint{t.key(), src.now, c.Actor, c.Variant}
		choices := w.cache.byEntry[k]
		for i := range choices {
			tr := &choices[i]
			if tr.matches(src.flat) {
				return tr, k
			}
		}
		if len(choices) < transitionsPerEntry && w.cache.payload < transitionBytes {
			w.record = &w.cache
			clear(w.record.marked[:])
			w.record.touched = w.record.touched[:0]
		}
	}
	return nil, k
}

// apply installs a cached continuation and its writes in the successor.
func (tr *transition) apply(dst *image, actor int) {
	dst.actors[actor] = tr.next
	for _, cell := range tr.writes {
		dst.flat[cell.addr] = cell.value
	}
}

// laneEffect records the new shared and lane IDs for a step that leaves other
// lanes untouched. Transition lookup still validates every read.
type laneEffect struct {
	shared, lane, nextShared, nextLane int64
}

// step runs and seals one successor, caching its effects when only fixed
// storage is involved.
func (w *workspace) step(dst, src *image, c Choice, k entryPoint) int64 {
	if c.Actor >= 0 {
		w.restore(&dst.actors[c.Actor])
	}
	dst.advanceWith(c, w)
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
					first := col.base + int64(index)*col.size
					inLane = inLane || (addr >= first && addr < first+col.size)
					if offset := addr - col.base; offset >= 0 && offset < col.size*int64(dst.indexed.n) && int(offset/col.size)+dst.indexed.first != c.Actor {
						tr.local = false
					}
				}
				tr.private = tr.private && inLane
				if reader := dst.indexed.readers[addr]; reader != 0 && reader != index+1 {
					tr.local = false
				}
			}
		}
		w.cache.payload += bytesOf(tr.inputs) + bytesOf(tr.writes) + bytesOf([]transition{tr})
		w.cache.byEntry[k] = append(w.cache.byEntry[k], tr)
	}
	return layout
}
