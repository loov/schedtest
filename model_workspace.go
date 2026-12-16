package schedtest

import "slices"

// workspace reuses one mutable stack per serial walk. Each gate saves live
// values before the next actor starts. Invariants and timer callbacks use
// separate stacks.
type workspace struct {
	cache     transitions
	starts    []bool
	owner     []int
	group     []int64
	changed   []bool
	actor     int
	conflict  bool
	record    *transitions
	frames    []frame
	registers [][]int64
	stack     []int64
}

// regs returns reusable register storage for one call depth.
func (w *workspace) regs(depth, n int) []int64 {
	if w == nil {
		return make([]int64, n)
	}
	for len(w.registers) <= depth {
		w.registers = append(w.registers, nil)
	}
	data := slices.Grow(w.registers[depth][:0], n)[:n]
	clear(data)
	w.registers[depth] = data
	return data
}

// restore expands a suspended thread's live registers into the workspace.
func (w *workspace) restore(t *thread) {
	w.frames = append(w.frames[:0], t.frames...)
	w.stack = append(w.stack[:0], t.stack...)
	t.frames, t.stack, t.frameID = w.frames, w.stack, 0
	for i := range t.frames {
		f := &t.frames[i]
		regs := w.regs(i, len(f.slots))
		f.keep[f.pc].unpack(regs, f.regs)
		f.regs = regs
		f.defers = slices.Clone(f.defers)
		f.locals = slices.Clip(f.locals)
	}
}

// fork copies a small heap into the next depth's storage to avoid interning
// pages that would live only until backtracking.
func (w *workspace) fork(dst, src *image) {
	actors := append(dst.actors[:0], src.actors...)
	timers := append(dst.timers[:0], src.timers...)
	flat := append(dst.flat[:0], src.flat...)
	*dst = *src
	dst.objects = slices.Clip(src.objects)
	dst.actors, dst.timers, dst.flat = actors, timers, flat
}
