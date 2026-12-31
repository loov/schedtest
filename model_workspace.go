package schedtest

import (
	"slices"

	"github.com/loov/schedtest/internal/modelruntime"
)

// workspace reuses one mutable stack per serial walk. Each gate saves live
// values before the next actor starts. Invariants and timer callbacks use
// separate stacks.
type workspace struct {
	executor  executor
	cache     transitions
	starts    []bool
	owner     []int
	group     []int64
	changed   []bool
	actor     int
	conflict  bool
	record    *transitions
	saved     bool // step added its result to the cache
	check     *laneChecker
	frames    []frame
	registers [][]int64
	defers    [][]int64
	locals    [][]object
	objects   []object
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

// deferBuffer returns private storage for a running frame. Saved
// continuations share interned lists which collection must not rewrite.
func (w *workspace) deferBuffer(depth, n int) []int64 {
	for len(w.defers) <= depth {
		w.defers = append(w.defers, nil)
	}
	buf := slices.Grow(w.defers[depth][:0], n)
	w.defers[depth] = buf
	return buf
}

// addLocal copies a saved layout only when the frame needs another local.
// A restored frame has no spare capacity, so it cannot change the snapshot.
func (w *workspace) addLocal(depth int, locals []object, next object) []object {
	if w == nil || len(locals) < cap(locals) {
		return append(locals, next)
	}
	for len(w.locals) <= depth {
		w.locals = append(w.locals, nil)
	}
	buf := slices.Grow(w.locals[depth][:0], len(locals)+1)
	buf = append(buf, locals...)
	buf = append(buf, next)
	w.locals[depth] = buf
	return buf
}

// restore expands a suspended thread's live registers into the workspace.
func (w *workspace) restore(t *thread) {
	if t.frameID == 0 && len(t.frames) > 0 {
		panic(modelruntime.Limitation("internal error: restore of a running thread"))
	}
	w.frames = append(w.frames[:0], t.frames...)
	w.stack = append(w.stack[:0], t.stack...)
	t.frames, t.stack, t.frameID = w.frames, w.stack, 0
	for i := range t.frames {
		f := &t.frames[i]
		regs := w.regs(i, len(f.slots))
		f.keep[f.pc].Unpack(regs, f.regs)
		f.regs = regs
		if len(f.defers) > 0 {
			f.defers = append(w.deferBuffer(i, len(f.defers)), f.defers...)
		}
		f.locals = slices.Clip(f.locals)
	}
}

// fork copies a small heap into the next depth's storage to avoid interning
// pages that would live only until backtracking.
func (w *workspace) fork(dst, src *image) {
	if src.flat == nil {
		src.mustBeSealed()
	}
	actors := append(dst.actors[:0], src.actors...)
	timers := append(dst.timers[:0], src.timers...)
	// A paged source must not leave an empty flat heap in dst, which
	// would switch it to the flat runner.
	var flat []int64
	if src.flat != nil {
		flat = append(dst.flat[:0], src.flat...)
	}
	*dst = *src
	dst.objects = slices.Clip(src.objects)
	dst.actors, dst.timers, dst.flat = actors, timers, flat
}
