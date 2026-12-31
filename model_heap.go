package schedtest

import (
	"cmp"
	"go/types"
	"slices"
	"sort"

	"github.com/loov/schedtest/internal/modelruntime"
	"github.com/loov/schedtest/internal/search"
	"golang.org/x/tools/go/ssa"
)

// object describes a heap allocation. Setup addresses stay fixed. Later
// objects receive addresses in first-reference order so allocation order
// cannot distinguish states. Interior pointers keep their offsets.
type object struct {
	base, size int64
	elem       types.Type
}

// allocateSlice bounds a single backing array independently of the
// total heap budget. Callers that multiply by a stride check overflow
// before computing the word count.
func (v *executor) allocateSlice(words int64, elem types.Type) int64 {
	if words > maxWords {
		panic(modelruntime.Limitation("model allocation limit exceeded"))
	}
	return v.allocate(words, elem)
}

// allocate reserves heap words and records the element type for collection.
func (v *executor) allocate(size int64, elem types.Type) int64 {
	if v.mode == inInvariant {
		panic(search.Misuse("heap allocation in invariant"))
	}
	if size == 0 {
		return -1
	} // non-nil empty slice
	base := v.image.alloc(size)
	// A fork starts with a clipped, immutable layout. Copy it only when
	// this step allocates, then keep the buffer for the next step.
	if w := v.work; w != nil && len(v.objects) == cap(v.objects) {
		buf := slices.Grow(w.objects[:0], len(v.objects)+1)
		w.objects = append(buf, v.objects...)
		v.objects = w.objects
	}
	if v.mode == inContract && v.outer == inSetup {
		if v.contractTemps == nil {
			v.contractTemps = make(map[int64]bool)
		}
		v.contractTemps[base] = true
	}
	v.objects = append(v.objects, object{base, size, elem})
	return base
}

// heapRef records how many words a reference can read. A negative length
// keeps the entire object, including through interior pointers.
type heapRef struct{ addr, words int64 }

// traceBuffers holds reusable work space for tracing a successor's heap.
type traceBuffers struct {
	work                            workspace
	forwarded, data, live, layout   []int64
	refs                            []heapRef
	order, pendingTimers, preserved []int
	channelTimers                   []timer
	heapLive                        []int64
	// traceType and traceCache remember the previous layout, since
	// consecutive objects usually share a type.
	traceType  types.Type
	traceCache traceLayout
}

// traceLayout returns the layout of t through a one-entry cache.
func (g *collector) traceLayout(t types.Type) traceLayout {
	if t != g.traceType || t == nil {
		g.traceType, g.traceCache = t, g.modelExecution.traceLayout(t)
	}
	return g.traceCache
}

// collector copies reachable objects and rewrites references to their new
// addresses.
type collector struct {
	*image
	*traceBuffers
	cursor    int
	recording bool
	children  map[int64][]int64 // cancellation source to its registered children
	visit     visitor
	found     func(closure int64) // if set, gets every closure
	// captured, if set, replaces the value of a captured variable.
	captured func(fn *ssa.Function, i int, x int64) int64
}

// visitor receives the address in a reference and the number of words the
// reference covers. It returns the address to store instead.
type visitor func(addr, size int64) int64

// actorRef lies above every heap and stack address.
const actorRef = 1 << 50

// actorHandle keeps registered actors distinct from ordinary pointers,
// including new(Actor), while the lane checks can still rename them.
func actorHandle(slot int) int64 { return actorRef + 1 + int64(slot) }

// visiting returns a collector that passes each reference to visit instead of
// moving objects, for code that inspects or renames references.
func (s *image) visiting(visit visitor) *collector {
	return &collector{image: s, traceBuffers: &s.trace, visit: visit}
}

// address relocates a pointer while preserving its offset within the object.
func (g *collector) address(addr int64) int64 {
	return g.relocate(addr, -1)
}

func (g *collector) relocate(addr, words int64) int64 {
	if g.visit != nil {
		return g.visit(addr, 1)
	}
	if addr < g.fixedEnd || addr >= stackBase {
		return addr
	}
	if g.recording {
		g.refs = append(g.refs, heapRef{addr, words})
	}
	i := objectIndex(g.objects, addr)
	if i < 0 {
		panic(modelruntime.Limitation("internal error: invalid heap reference"))
	}
	obj := g.objects[i]
	if words >= 0 {
		if _, scalar := obj.elem.Underlying().(*types.Basic); !scalar {
			words = -1
		}
	}
	if words < 0 {
		g.live[i] = obj.size
	} else {
		g.live[i] = max(g.live[i], addr-obj.base+words)
	}
	if g.forwarded[i] == 0 {
		g.forwarded[i] = g.fixedEnd + int64(len(g.data))
		g.order = append(g.order, i)
		start := len(g.data)
		g.data = g.data[:start+int(obj.size)]
		// A scalar slice that stays at the same address needs no pointer
		// rewriting. Leave its live prefix in the original pages.
		_, basic := obj.elem.Underlying().(*types.Basic)
		if obj.size >= 16 && g.forwarded[i] == obj.base && basic && g.wordKind(obj.elem) == traceScalar {
			g.preserved = append(g.preserved, i)
		} else {
			g.readWords(obj.base, g.data[start:])
		}
	}
	return g.forwarded[i] + addr - obj.base
}

// closure rewrites the references captured by a packed function value.
func (g *collector) closure(id int64) int64 {
	if id <= 0 {
		// Zero is a nil function and nilFunc a nil callback.
		return id
	}
	if g.found != nil {
		g.found(id)
	}
	data := g.values[id]
	var changed []int64
	if data[0] == stopCallback {
		if handle := g.address(data[1]); handle != data[1] {
			return g.pack(stopCallback, handle)
		}
		return id
	}
	for i, v := range g.list[data[0]].fn.FreeVars {
		x := data[i+1]
		if g.captured != nil {
			x = g.captured(g.list[data[0]].fn, i, x)
		}
		if next := g.value(v.Type(), x); next != data[i+1] {
			if changed == nil {
				changed = slices.Clone(data)
			}
			changed[i+1] = next
		}
	}
	if changed == nil {
		return id
	}
	return g.pack(changed...)
}

// deferred relocates references saved for a deferred call.
func (g *collector) deferred(id int64) int64 {
	orig := g.values[id]
	var data []int64
	set := func(i int, x int64) {
		if data == nil {
			if x == orig[i] {
				return
			}
			data = slices.Clone(orig)
		}
		data[i] = x
	}
	switch {
	case orig[0] == 0:
		// Go panics when it calls a nil deferred function, so the
		// arguments are never read. Drop them instead of tracing.
		if len(orig) == 1 {
			return id
		}
		return g.pack(0)
	case orig[0] < 0:
		for i, t := range g.modelExecution.deferred[-orig[0]-1].operands {
			set(i+1, g.value(t, orig[i+1]))
		}
	default:
		fn := g.closure(orig[0])
		set(0, fn)
		if g.values[fn][0] == stopCallback {
			break
		}
		for i, v := range g.list[g.values[fn][0]].fn.Params {
			set(i+1, g.value(v.Type(), orig[i+1]))
		}
	}
	if data == nil {
		return id
	}
	return g.pack(data...)
}

// value traces packed register and closure values. In memory, structs and
// arrays occupy consecutive words.
func (g *collector) value(t types.Type, x int64) int64 {
	if x == 0 {
		return 0
	}
	var buf [8]int64
	var changed []int64
	set := func(i int64, next int64) {
		if next != g.values[x][i] {
			if changed == nil {
				changed = append(buf[:0], g.values[x]...)
			}
			changed[i] = next
		}
	}
	if tuple, ok := t.(*types.Tuple); ok {
		for i := range tuple.Len() {
			set(int64(i), g.value(tuple.At(i).Type(), g.values[x][i]))
		}
	} else {
		layout := g.traceLayout(t)
		if len(layout.cells) == 0 {
			return x
		}
		if layout.stride == 1 {
			c := layout.cells[0]
			return g.word(c.kind, c.typ, x)
		}
		for _, c := range layout.cells {
			set(c.addr, g.word(c.kind, c.typ, g.values[x][c.addr]))
		}
	}
	if changed == nil {
		return x
	}
	return g.pack(changed...)
}

// A modeled type can have a different memory layout from its Go type.
// Classify each declaration once, including all instances of atomic.Pointer.
type traceKind uint8

const (
	traceUnderlying traceKind = iota
	traceScalar
	traceAddress
	traceBox
	traceHandle
	traceSlice
	traceSliceLen
	traceClosure
	tracePacked
)

func (p *modelExecution) traceKind(t types.Type) traceKind {
	n, ok := types.Unalias(t).(*types.Named)
	if !ok {
		return traceUnderlying
	}
	if k, ok := p.traceKinds[n.Obj()]; ok {
		return k
	}
	k, ok := specialKind(n)
	if !ok {
		k = traceUnderlying
	}
	p.traceKinds[n.Obj()] = k
	return k
}

// wordKind selects the operation for a single word. Structs and arrays
// need their field layout in memory and their packed value in a register.
func (p *modelExecution) wordKind(t types.Type) traceKind {
	if _, ok := t.(*backing); ok {
		return tracePacked
	}
	switch k := p.traceKind(t); k {
	case traceAddress, traceBox, traceScalar:
		return k
	}
	switch u := t.Underlying().(type) {
	case *types.Basic:
		if u.Kind() == types.UnsafePointer {
			return traceAddress
		}
		return traceScalar
	case *types.Map, *types.Chan:
		return traceAddress
	case *types.Interface:
		return traceBox
	case *types.Pointer:
		if p.traceKind(u.Elem()) == traceHandle {
			// Setup handles have fixed addresses, but actors can
			// allocate their own values of both handle types.
			return traceHandle
		}
		return traceAddress
	case *types.Slice:
		// Append overwrites spare capacity unless a reslice or another
		// reference can expose those words.
		if b, ok := u.Elem().Underlying().(*types.Basic); ok && b.Kind() != types.UnsafePointer && !p.resliced[b.Kind()] {
			return traceSliceLen
		}
		return traceSlice
	case *types.Signature:
		return traceClosure
	}
	return traceUnderlying
}

func (g *collector) word(kind traceKind, t types.Type, x int64) int64 {
	if x == 0 {
		return 0
	}
	switch kind {
	case traceAddress:
		// Built-in contexts are addresses. Context implementations created
		// by the scenario use the same tagged boxes as other interfaces.
		// Likewise a Locker holds a *sync.Mutex address or a box.
		if kindOf(x) == wordBox {
			switch special(t) {
			case "context.Context", "sync.Locker":
				return g.boxed(x)
			}
		}
		if g.visit != nil {
			return g.visit(x, pointeeWidth(t))
		}
		return g.address(x)
	case traceHandle:
		return g.address(x)
	case traceBox:
		return g.boxed(x)
	case traceClosure:
		return g.closure(x)
	case tracePacked:
		return g.packed(t.(*backing), x)
	case traceSlice, traceSliceLen:
		header := g.values[x]
		base := int64(-1)
		if g.visit != nil {
			n := header[1]
			if n == 0 || g.indexed != nil && g.indexed.spare {
				n = header[2]
			}
			if n == 0 {
				return x
			}
			elem := t.Underlying().(*types.Slice).Elem()
			size := n * sliceStride(elem)
			if size == 0 {
				size = width(elem)
			}
			base = g.visit(header[0], size)
		} else if header[2] > 0 {
			words := int64(-1)
			if kind == traceSliceLen {
				words = header[1]
			}
			base = g.relocate(header[0], words)
		}
		if base == header[0] {
			return x
		}
		return g.pack(base, header[1], header[2])
	case traceUnderlying:
		return g.value(t, x)
	}
	return x
}

// pointeeWidth counts the words behind an address of type t. Handles such as
// maps and channels point at one object, so any word of it identifies them.
func pointeeWidth(t types.Type) int64 {
	switch u := t.Underlying().(type) {
	case *types.Pointer:
		return width(u.Elem())
	case *types.Struct:
		if n, ok := types.Unalias(t).(*types.Named); ok && isSpecial(t, "sync/atomic", "Pointer") {
			return width(n.TypeArgs().At(0))
		}
	}
	return 1
}

// A moving object has the same reference offsets on every collection.
// Cache one element so a long slice does not expand the layout.
type traceLayout struct {
	stride int64
	cells  []rootCell
}

func (p *modelExecution) traceLayout(t types.Type) traceLayout {
	if layout, ok := p.traceLayouts[t]; ok {
		return layout
	}
	layout := traceLayout{width(t), p.appendRoots(nil, 0, t, 1)}
	p.retained += bytesOf(layout.cells)
	p.traceLayouts[t] = layout
	return layout
}

func (g *collector) fields(cells []rootCell, data []int64) {
	for _, r := range cells {
		data[r.addr] = g.word(r.kind, r.typ, data[r.addr])
	}
}

// scan follows references from copied objects until the work list is empty.
func (g *collector) scan() {
	for g.cursor < len(g.order) {
		i := g.order[g.cursor]
		g.cursor++
		obj := g.objects[i]
		if b, ok := obj.elem.(*backing); ok {
			if b.kind == contextStorage {
				for _, child := range g.children[obj.base] {
					g.address(child)
				}
			}
			b.cells(obj.size, func(j int64, t types.Type) {
				k := g.forwarded[i] - g.fixedEnd + j
				g.data[k] = g.word(g.wordKind(t), t, g.data[k])
			})
			continue
		}
		layout := g.traceLayout(obj.elem)
		if len(layout.cells) == 0 {
			continue
		}
		size := layout.stride
		for j := int64(0); j < obj.size; j += size {
			start := g.forwarded[i] - g.fixedEnd + j
			g.fields(layout.cells, g.data[start:])
		}
	}
}

// waits traces the addresses an actor waits on or holds.
func (g *collector) waits(t *thread) {
	t.join = g.address(t.join)
	t.mutex = g.address(t.mutex)
	t.cond = g.address(t.cond)
	t.signal = g.address(t.signal)
	if t.held != 0 {
		var buf [8]int64
		var held []int64
		for j, entry := range g.values[t.held] {
			var next int64
			if entry < 0 {
				next = -g.address(-entry)
			} else {
				next = g.address(entry)
			}
			if next != entry {
				if held == nil {
					held = append(buf[:0], g.values[t.held]...)
				}
				held[j] = next
			}
		}
		if held != nil {
			t.held = g.pack(held...)
		}
	}
}

// continuation traces the live registers, deferred calls and locals of a thread
// whose frames the caller owns.
func (g *collector) continuation(t *thread) {
	for k, f := range t.frames {
		for _, r := range g.registerRoots(&f) {
			f.regs[r.addr] = g.word(r.kind, r.typ, f.regs[r.addr])
		}
		if f.cas != 0 {
			t.frames[k].cas = g.boxed(f.cas)
		}
		if f.unwind.panics() {
			t.frames[k].panicValue = g.word(g.wordKind(anyType), anyType, f.panicValue)
		}
		for j, d := range f.defers {
			f.defers[j] = g.deferred(d)
		}
		for _, local := range f.locals {
			g.fields(g.modelExecution.traceLayout(local.elem).cells, t.stack[local.base:])
		}
	}
}

// traceContexts roots unfinished cancellation walks and deadlines, which
// can advance the clock even after all handles have been dropped. A live
// cancellation source also keeps its children, including children with
// only Done listeners. The creation-order list itself owns no references.
func (g *collector) traceContexts() {
	if g.contextRoot == 0 {
		return
	}
	for a := g.load(g.contextRoot); a != 0; a = g.load(a + ctxNext) {
		if a < g.fixedEnd {
			continue
		}
		if g.load(a+ctxDeadlineKind) == ownDeadline || g.load(a+ctxErr) != 0 {
			g.address(a)
			continue
		}
		parent := g.cancelSource(g.load(a + ctxParent))
		if parent <= 0 {
			continue
		}
		if parent < g.fixedEnd {
			g.address(a)
			continue
		}
		if g.children == nil {
			g.children = make(map[int64][]int64)
		}
		g.children[parent] = append(g.children[parent], a)
	}
}

// linkContexts rebuilds the scheduler's list in creation order after
// tracing all roots, including actors and callbacks. The setup words stay
// in the heap and the moving words are still in the copy buffer.
func (g *collector) linkContexts() {
	if g.contextRoot == 0 {
		return
	}
	link := g.contextRoot
	set := func(next int64) {
		if link < g.fixedEnd {
			if g.load(link) != next {
				g.store(link, next)
			}
		} else {
			g.data[link-g.fixedEnd] = next
		}
	}
	var tail int64
	for a := g.load(g.contextRoot); a != 0; a = g.load(a + ctxNext) {
		if moved := g.reached(a); moved != 0 {
			set(moved)
			tail = moved
			link = moved + ctxNext
		}
	}
	set(0)
	if g.load(g.contextTail) != tail {
		g.store(g.contextTail, tail)
	}
}

// traceTimers keeps deadlines that advance the clock even if no actor
// holds the handle. Tickers and inactive timers only matter if an actor
// can reset the handle or observe the channel. A callback can capture
// its own timer, so trace stopped callbacks only after reaching their
// handles from elsewhere. A context callback can also run when its
// cancellation source remains reachable.
//
// It also puts the timers in an order that does not depend on which actor
// started one first, since starting a channel timer is not a write that
// other steps conflict with. Channel timers follow the callbacks, by the
// address of their channel. Those whose channel nothing can reach differ
// only in what channelOrder compares. Callbacks keep their order, because
// it decides which actor slot runs each one.
func (g *collector) traceTimers() {
	// Setup timers keep their index for the lanes, even after a
	// context callback has fired or stopped and cleared its entry.
	first := g.fixedTimers
	for i := range first {
		g.traceTimer(i)
	}
	pending, channels := g.pendingTimers[:0], g.channelTimers[:0]
	kept := g.timers[:first]
	for _, tm := range g.timers[first:] {
		if tm.handle == 0 {
			continue // stopped or fired context callback
		}
		if tm.callback == 0 {
			channels = append(channels, tm)
			continue
		}
		kept = append(kept, tm)
		if i := len(kept) - 1; tm.due != 0 {
			g.traceTimer(i)
		} else {
			pending = append(pending, i)
		}
	}
	g.scan()
	g.pendingTimers, g.channelTimers = pending[:0], channels[:0]
	for len(pending) > 0 {
		rest := pending[:0]
		for _, i := range pending {
			if g.reached(kept[i].handle) != 0 || g.reached(kept[i].ctx) != 0 {
				g.traceTimer(i)
			} else {
				rest = append(rest, i)
			}
		}
		if len(rest) == len(pending) {
			for _, i := range rest {
				kept[i] = timer{}
			}
			callbacks := slices.DeleteFunc(kept[first:], func(tm timer) bool { return tm.handle == 0 })
			kept = kept[:first+len(callbacks)]
			break
		}
		// A newly reachable closure can retain another stopped timer.
		g.scan()
		pending = rest
	}
	// A channel holds no references, so no more timers become reachable.
	if len(channels) > 1 {
		slices.SortFunc(channels, g.channelOrder)
	}
	for _, tm := range channels {
		// Like delay, ignore an unattended ticker's deadline. A one-shot
		// timer can advance the clock without a waiting receiver.
		if tm.period == 0 && tm.due != 0 || g.reached(tm.handle) != 0 || g.reached(g.load(tm.handle+timerDelivery)) != 0 {
			kept = append(kept, tm)
			g.traceTimer(len(kept) - 1)
		}
	}
	g.timers = kept
	g.scan()
}

// channelOrder compares two channel timers by the new address of the
// channel, with unreachable ones last, and those by the state that decides
// when they tick.
func (g *collector) channelOrder(a, b timer) int {
	x, y := g.load(a.handle+timerDelivery), g.load(b.handle+timerDelivery)
	// Unreachable channels have address zero, which wraps to the top.
	if order := cmp.Or(cmp.Compare(uint64(g.reached(x)-1), uint64(g.reached(y)-1)), cmp.Compare(a.due, b.due), cmp.Compare(a.period, b.period)); order != 0 {
		return order
	}
	if order := cmp.Compare(g.load(x+2), g.load(y+2)); order != 0 {
		return order
	}
	return cmp.Compare(g.load(x+3), g.load(y+3))
}

func (g *collector) traceTimer(i int) {
	tm := &g.timers[i]
	tm.callback = g.closure(tm.callback)
	tm.handle = g.address(tm.handle)
	tm.ctx = g.address(tm.ctx)
}

// reached returns the new address of an allocation, or zero if nothing
// refers to it yet. Setup allocations stay live at their original address.
func (g *collector) reached(addr int64) int64 {
	if addr <= 0 {
		return 0
	}
	if addr < g.fixedEnd {
		return addr
	}
	i := objectIndex(g.objects, addr)
	if i < 0 || g.objects[i].base != addr {
		return 0
	}
	return g.forwarded[i]
}

// objectAt returns the descriptor of the allocation that holds addr, or nil.
func (s *image) objectAt(addr int64) *object {
	objects := s.objects
	if addr < s.fixedEnd {
		objects = s.fixed
	}
	if i := objectIndex(objects, addr); i >= 0 {
		return &objects[i]
	}
	return nil
}

// objectIndex lets the collector index its forwarding table by the moving
// allocation alone. A gap between allocations has no index.
func objectIndex(objects []object, addr int64) int {
	i := sort.Search(len(objects), func(i int) bool { return objects[i].base > addr }) - 1
	if i < 0 || addr >= objects[i].base+objects[i].size {
		return -1
	}
	return i
}

// rootCell identifies a heap word or live register and how to relocate it.
type rootCell struct {
	addr int64
	kind traceKind
	typ  types.Type
}

// registerRoots preserves slot order because the collector assigns new
// addresses in first-reference order.
func (p *modelExecution) registerRoots(f *frame) []rootCell {
	l := f.registerLayout()
	if l.roots == nil {
		l.roots = []rootCell{}
		for _, slot := range l.Slots() {
			t := f.types[slot]
			if k := p.wordKind(t); k != traceScalar {
				l.roots = append(l.roots, rootCell{int64(slot), k, t})
			}
		}
	}
	return l.roots
}

// appendRoots checks one element before expanding a repeated layout so scalar
// arrays add no work to later collections.
func (p *modelExecution) appendRoots(dst []rootCell, base int64, t types.Type, count int64) []rootCell {
	if count == 0 {
		return dst
	}
	if b, ok := t.(*backing); ok {
		b.cells(count, func(j int64, t types.Type) { dst = append(dst, rootCell{base + j, p.wordKind(t), t}) })
		return dst
	}
	start := len(dst)
	switch k := p.wordKind(t); k {
	case traceScalar:
		return dst
	case traceUnderlying:
		switch u := t.Underlying().(type) {
		case *types.Array:
			dst = p.appendRoots(dst, base, u.Elem(), u.Len())
		case *types.Struct:
			addr := base
			for field := range u.Fields() {
				dst = p.appendRoots(dst, addr, field.Type(), 1)
				addr += width(field.Type())
			}
		}
	default:
		dst = append(dst, rootCell{base, k, t})
	}
	cells := dst[start:]
	if len(cells) == 0 || count == 1 {
		return dst
	}
	stride := width(t)
	for i := int64(1); i < count; i++ {
		for _, cell := range cells {
			dst = append(dst, rootCell{cell.addr + i*stride, cell.kind, cell.typ})
		}
	}
	return dst
}

// setupRoots lists the setup words that can hold references.
func (s *image) setupRoots() []rootCell {
	if s.roots != nil {
		return s.roots
	}
	roots := []rootCell{}
	for _, obj := range s.fixed {
		roots = s.appendRoots(roots, obj.base, obj.elem, obj.size/width(obj.elem))
	}
	s.roots = roots
	return roots
}

// collect compacts reachable allocations after setup and returns the resulting
// layout ID.
func (s *image) collect() int64 {
	s.moved = false
	if len(s.objects) == 0 {
		s.lastLayout, s.closed = 0, false
		return 0
	}
	if s.closed && !s.heapTouched && s.failure == "" {
		// The heap roots reach the same objects in the same order with
		// the same live words, and actors and timers keep nothing more.
		return s.lastLayout
	}
	s.closed = false
	if s.failure != "" {
		s.moved = true
		// A fault can leave invalid roots. Preserve the allocation order
		// without following those roots so diagnostics can reload the state.
		layout := s.trace.layout[:0]
		for _, obj := range s.objects {
			layout = append(layout, obj.size, s.layoutID(obj.elem))
		}
		s.trace.layout = layout
		id := s.pack(layout...)
		if s.objectLayouts[id] == nil {
			s.objectLayouts[id] = slices.Clone(s.objects)
			s.retained += bytesOf(s.objects)
		}
		s.objects = s.objectLayouts[id]
		s.lastLayout = id
		return id
	}
	// Setup addresses never move. Visit only their reference cells
	// and reserve space for the moving region before scanning it.
	if s.rootMask == nil && len(s.setupRoots()) > 0 {
		s.rootMask = make([]uint64, (s.fixedEnd+63)/64)
		for _, root := range s.roots {
			if root.addr < s.fixedEnd {
				s.rootMask[root.addr/64] |= 1 << (root.addr % 64)
			}
		}
	}
	g := collector{image: s, traceBuffers: &s.trace}
	g.forwarded = slices.Grow(g.forwarded[:0], len(s.objects))[:len(s.objects)]
	clear(g.forwarded)
	g.live = slices.Grow(g.live[:0], len(s.objects))[:len(s.objects)]
	clear(g.live)
	g.order, g.layout = g.order[:0], g.layout[:0]
	g.preserved = g.preserved[:0]
	// scan holds slices into data while address appends reachable objects.
	g.data = slices.Grow(g.data[:0], int(s.size-s.fixedEnd))
	g.traceContexts()
	for _, root := range s.roots {
		old := s.load(root.addr)
		if old == 0 {
			continue
		}
		if next := g.word(root.kind, root.typ, old); next != old {
			s.store(root.addr, next)
		}
	}
	g.scan()
	// Record what the heap roots keep, to tell whether actors and timers
	// keep more, see image.closed.
	heapOnly := len(g.order)
	g.heapLive = g.heapLive[:0]
	for _, i := range g.order {
		g.heapLive = append(g.heapLive, g.live[i])
	}
	for i, actor := range s.actors {
		if len(actor.frames) == 0 {
			continue
		}
		t := &s.actors[i]
		g.waits(t)
		// Interned frames always contain the same pointer words. Trace
		// their targets in order and unpack only if an address moves.
		if actor.frameID != 0 {
			refs, seen := s.frameRefs[actor.frameID]
			if seen {
				moved := false
				for _, ref := range refs {
					if g.relocate(ref.addr, ref.words) != ref.addr {
						moved = true
					}
				}
				if !moved {
					continue
				}
			}
			g.work.restore(t)
			g.recording = !seen
			g.refs = g.refs[:0]
		}
		g.continuation(t)
		if actor.frameID != 0 {
			if g.recording {
				s.frameRefs[actor.frameID] = slices.Clone(g.refs)
				s.retained += bytesOf(g.refs)
				g.recording = false
			}
			// Save before the collector restores the next actor into work.
			s.save(t)
		}
	}
	g.traceTimers()
	g.linkContexts()
	// Objects allocated in this step have no addresses that a
	// sibling step could have recorded. A dropped object counts as moved.
	for i := range s.objects {
		if obj := s.objects[i]; obj.base < s.stepBase && g.forwarded[i] != obj.base {
			s.moved = true
			break
		}
	}
	var layout int64
	if len(g.order) == 0 {
		s.objects = nil
	} else {
		for _, i := range g.order {
			obj := s.objects[i]
			g.layout = append(g.layout, obj.size, s.layoutID(obj.elem))
			if g.live[i] < obj.size {
				start := g.forwarded[i] - s.fixedEnd
				clear(g.data[start+g.live[i] : start+obj.size])
			}
		}
		layout = s.pack(g.layout...)
		objects := s.objectLayouts[layout]
		if objects == nil {
			objects = make([]object, len(g.order))
			for j, i := range g.order {
				obj := s.objects[i]
				obj.base = g.forwarded[i]
				objects[j] = obj
			}
			s.objectLayouts[layout] = objects
			s.retained += bytesOf(objects)
		}
		s.objects = objects
	}
	end := s.fixedEnd + int64(len(g.data))
	words := g.data[:s.size-s.fixedEnd]
	clear(words[len(g.data):])
	// Forwarding order is address order in the compacted heap. Write
	// the gaps and any dead tail, including truncated slice capacity.
	var at int64
	for _, i := range g.preserved {
		start := g.forwarded[i] - s.fixedEnd
		s.writeWords(s.fixedEnd+at, words[at:start])
		at = start + g.live[i]
	}
	s.writeWords(s.fixedEnd+at, words[at:])
	s.size = end
	if s.flat != nil {
		s.flat = s.flat[:end]
	}
	s.closed = len(g.order) == heapOnly
	for j, i := range g.order[:heapOnly] {
		s.closed = s.closed && g.live[i] == g.heapLive[j]
	}
	s.lastLayout = layout
	return layout
}

// layoutID assigns a program-local identity to a Go type used in a memory
// layout. Identical types share an ID even when the type checker created
// them separately, as it does for [2]int at two allocation sites.
func (p *modelExecution) layoutID(t types.Type) int64 {
	if id := p.layouts[t]; id != 0 {
		return id
	}
	c := p.canonical(t)
	id := p.layouts[c]
	if id == 0 {
		p.layoutCount++
		id = p.layoutCount
		p.layouts[c] = id
	}
	p.layouts[t] = id
	return id
}

// canonical returns the first type seen that is identical to t. Anything
// that keys a map by a type to tell states apart must use this. Backing
// stores are interned with canonical element types already and, like a
// missing element type, are returned as they are.
func (p *modelExecution) canonical(t types.Type) types.Type {
	if _, ok := t.(*backing); ok || t == nil {
		return t
	}
	if c, ok := p.identical.At(t).(types.Type); ok {
		return c
	}
	p.identical.Set(t, t)
	return t
}

// saveLocals shares immutable layouts across frames. The workspace can
// reuse the original slice as soon as the actor suspends.
func (p *modelExecution) saveLocals(f *frame) int64 {
	if len(f.locals) == 0 {
		return 0
	}
	ids := p.parts[:0]
	for _, local := range f.locals {
		ids = append(ids, local.base, p.layoutID(local.elem))
	}
	p.parts = ids
	id := p.pack(ids...)
	if p.localLayouts[id] == nil {
		p.localLayouts[id] = slices.Clone(f.locals)
		p.retained += bytesOf(f.locals)
	}
	f.locals = p.localLayouts[id]
	return id
}
