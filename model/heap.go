package model

import (
	"go/types"
	"slices"
	"sort"
)

// Keep the setup layout fixed. After setup, number objects by first
// reference from the shared state and actors, independent of which actor
// allocated first. Interior pointers retain their offset in the object.
type object struct {
	base, size word
	elem       types.Type
}

func (v *vm) allocate(size word, elem types.Type) word {
	if v.check {
		panic("heap allocation in invariant")
	}
	if size == 0 {
		return -1
	} // non-nil empty slice
	base := v.image.alloc(size)
	v.objects = append(v.objects, object{base, size, elem})
	return base
}

type collector struct {
	*image
	forwarded []word
	order     []int
	cursor    int
	data      []word
}

func (g *collector) address(addr word) word {
	if addr <= 0 || addr >= stackBase {
		return addr
	}
	i := sort.Search(len(g.objects), func(i int) bool { return g.objects[i].base > addr }) - 1
	if i < 0 || addr >= g.size {
		panic("invalid heap reference")
	}
	obj := g.objects[i]
	if g.forwarded[i] == 0 {
		g.forwarded[i] = word(len(g.data))
		g.order = append(g.order, i)
		for j := obj.base; j < obj.base+obj.size; j++ {
			g.data = append(g.data, g.memory[j/16].data[j%16])
		}
	}
	return g.forwarded[i] + addr - obj.base
}

func (g *collector) closure(id word) word {
	if id == 0 {
		return 0
	}
	data := slices.Clone(g.values[id])
	for i, v := range g.list[data[0]].fn.FreeVars {
		data[i+1] = g.value(v.Type(), data[i+1])
	}
	return g.pack(data...)
}

func (g *collector) deferred(id word) word {
	data := slices.Clone(g.values[id])
	if data[0] == deferredLock || data[0] == deferredUnlock {
		data[1] = g.address(data[1])
	} else {
		data[0] = g.closure(data[0])
		for i, v := range g.list[g.values[data[0]][0]].fn.Params {
			data[i+1] = g.value(v.Type(), data[i+1])
		}
	}
	return g.pack(data...)
}

// Values in registers and closure environments are packed. Structs and
// arrays in memory occupy consecutive words instead.
func (g *collector) value(t types.Type, x word) word {
	if x == 0 {
		return 0
	}
	if tuple, ok := t.(*types.Tuple); ok {
		data := slices.Clone(g.values[x])
		for i := range tuple.Len() {
			data[i] = g.value(tuple.At(i).Type(), data[i])
		}
		return g.pack(data...)
	}
	if width(t) == 1 {
		data := [1]word{x}
		g.fields(t, data[:])
		return data[0]
	}
	data := slices.Clone(g.values[x])
	g.fields(t, data)
	return g.pack(data...)
}

func (g *collector) fields(t types.Type, data []word) {
	switch special(t) {
	case "sync.Cond", "sync.Locker":
		data[0] = g.address(data[0])
		return
	case "sync.Mutex", "time.Time", "time.Timer":
		return
	}
	switch u := t.Underlying().(type) {
	case *types.Pointer:
		switch special(u.Elem()) {
		case "time.Timer", "github.com/loov/schedtest.Actor", "github.com/loov/schedtest.Scenario":
			return
		}
		data[0] = g.address(data[0])
	case *types.Slice:
		if data[0] != 0 {
			header := g.values[data[0]]
			base := word(-1)
			if header[2] > 0 {
				base = g.address(header[0])
			}
			data[0] = g.pack(base, header[1], header[2])
		}
	case *types.Signature:
		data[0] = g.closure(data[0])
	case *types.Struct:
		for field := range u.Fields() {
			g.fields(field.Type(), data)
			data = data[width(field.Type()):]
		}
	case *types.Array:
		for range u.Len() {
			g.fields(u.Elem(), data)
			data = data[width(u.Elem()):]
		}
	}
}

func (g *collector) scan() {
	for g.cursor < len(g.order) {
		i := g.order[g.cursor]
		g.cursor++
		obj := g.objects[i]
		for j := word(0); j < obj.size; j += width(obj.elem) {
			start := g.forwarded[i] + j
			g.fields(obj.elem, g.data[start:])
		}
	}
}

func (s *image) collect() word {
	if len(s.objects) == s.fixed || s.failure != "" {
		return 0
	}
	// Reserve the entire old heap. Scanning a field may append the object
	// it points to, but must never invalidate a slice into the new heap.
	g := collector{image: s, forwarded: make([]word, len(s.objects)), data: make([]word, 1, s.size)}
	for _, obj := range s.objects[:s.fixed] {
		g.address(obj.base)
	}
	g.scan()
	for i, actor := range s.actors {
		if len(actor.frames) == 0 {
			continue
		}
		t := actor.clone()
		t.mutex = g.address(t.mutex)
		t.cond = g.address(t.cond)
		t.signal = g.address(t.signal)
		for _, f := range t.frames {
			f.clearDead()
			for i, x := range f.regs {
				if x != 0 {
					f.regs[i] = g.value(f.types[i], x)
				}
			}
			for j, d := range f.defers {
				f.defers[j] = g.deferred(d)
			}
			for _, local := range f.locals {
				g.fields(local.elem, t.stack[local.base:])
			}
		}
		s.actors[i] = t
	}
	for i, tm := range s.timers {
		s.timers[i].callback = g.closure(tm.callback)
	}
	g.scan()
	objects := make([]object, len(g.order))
	var layout []word
	for j, i := range g.order {
		obj := s.objects[i]
		obj.base = g.forwarded[i]
		objects[j] = obj
		if j >= s.fixed {
			layout = append(layout, obj.size, s.layoutID(obj.elem))
		}
	}
	s.objects = objects
	s.size = word(len(g.data))
	s.memory = s.memory[:(s.size+15)/16]
	for i, b := range s.memory {
		var next page
		copy(next[:], g.data[i*16:])
		if next != b.data {
			s.memory[i] = &block{data: next}
		}
	}
	if len(layout) == 0 {
		return 0
	}
	return s.pack(layout...)
}

func (p *program) layoutID(t types.Type) word {
	id := p.layouts[t]
	if id == 0 {
		id = word(len(p.layouts) + 1)
		p.layouts[t] = id
	}
	return id
}

func (p *program) localLayout(f frame) word {
	if len(f.locals) == 0 {
		return 0
	}
	var ids []word
	for _, local := range f.locals {
		ids = append(ids, local.base, p.layoutID(local.elem))
	}
	return p.pack(ids...)
}
