package model

import (
	"fmt"
	"go/types"
	"slices"
	"time"

	"github.com/loov/schedtest"
	"golang.org/x/tools/go/ssa"
)

// Lanes declares a slice indexed by interchangeable actors in a copied
// scenario. Actor first+i owns data[i]. ID is a named integer type used
// only for the actor's own zero-based index. Call once per parallel slice.
// Permuting these actors and their data must preserve every check.
func Lanes[ID ~int, T any](s *schedtest.Scenario, first int, zero ID, data []T) {}

// Scratch declares data dead at every scheduling point. Use it after
// Lanes for temporary buffers that are overwritten before every read.
// Symmetry searches may discard their contents between steps.
func Scratch[T any](s *schedtest.Scenario, data []T) {}

func (v *vm) scratchSlice(x ssa.Value) {
	if !v.setup || v.indexed == nil {
		panic("declare Scratch after Lanes in setup")
	}
	base, n, _, size := v.slice(x)
	if n > 0 {
		v.indexed.scratch = append(v.indexed.scratch, object{base, n * size, nil})
	}
}

type lanes struct {
	scratch  []object
	shared   []word
	captures []word
	first, n int
	id       types.Type
	columns  []object
	frames   map[[2]word]word
	classes  map[string]State
}

func (v *vm) lanes(args []ssa.Value) {
	if !v.setup {
		panic("Lanes belongs in scenario setup")
	}
	first := int(v.eval(args[1]))
	id := args[2].Type()
	if _, ok := id.(*types.Named); !ok || v.eval(args[2]) != 0 {
		panic("Lanes requires zero of a named integer type")
	}
	base, n, _, size := v.slice(args[3])
	if n < 2 || first < 0 || first > len(v.actors)-int(n) {
		panic("invalid actor range in Lanes")
	}
	l := v.indexed
	if l == nil {
		l = &lanes{first: first, n: int(n), id: id, frames: map[[2]word]word{}, classes: map[string]State{}}
		v.indexed = l
	}
	if l.first != first || l.n != int(n) || !types.Identical(id, l.id) {
		panic("Lanes ranges must match")
	}
	for _, col := range l.columns {
		if col.base < base+n*size && base < col.base+n*col.size {
			panic("overlapping Lanes")
		}
	}
	l.columns = append(l.columns, object{base, size, args[3].Type().Underlying().(*types.Slice).Elem()})
}

func (p *program) findCaptures(s *image) {
	l := p.indexed
	for addr := word(1); addr < s.fixedEnd; addr++ {
		private := false
		for _, c := range l.columns {
			private = private || addr >= c.base && addr < c.base+c.size*word(l.n)
		}
		for _, c := range l.scratch {
			private = private || addr >= c.base && addr < c.base+c.size
		}
		if !private {
			l.shared = append(l.shared, addr)
		}
	}
	for i := range l.n {
		t := s.actors[l.first+i].clone()
		var addr word
		for _, f := range t.frames {
			for j, free := range f.fn.FreeVars {
				ptr, ok := free.Type().(*types.Pointer)
				if ok && types.Identical(ptr.Elem(), l.id) {
					if addr != 0 || s.load(f.regs[j]) != word(i) {
						panic("expected one captured actor index per lane")
					}
					addr = f.regs[j]
				}
			}
		}
		l.captures = append(l.captures, addr)
	}
}

func (p *program) relative(t thread, index int) word {
	if t.frameID == 0 {
		return 0
	}
	l := p.indexed
	k := [2]word{t.frameID, word(index)}
	if id, ok := l.frames[k]; ok {
		return id
	}
	local := t.clone()
	for _, f := range local.frames {
		for _, i := range f.keep[f.pc].slots {
			if typ, ptr := f.types[i].Underlying().(*types.Pointer); ptr {
				if special(typ.Elem()) == "github.com/loov/schedtest.Actor" {
					if f.regs[i] == word(l.first+index+1) {
						f.regs[i] = word(l.first + 1)
					}
					continue
				}
				x := f.regs[i]
				if x != 0 && x == l.captures[index] {
					f.regs[i] = l.captures[0]
				}
				for _, c := range l.columns {
					if x >= c.base && x < c.base+word(l.n)*c.size {
						if (x-c.base)/c.size != word(index) {
							panic("actor points into another lane")
						}
						f.regs[i] = c.base + (x-c.base)%c.size
					}
				}
			}
			if types.Identical(f.types[i], l.id) {
				if f.regs[i] != word(index) {
					panic(fmt.Sprintf("actor %d holds another actor's index", index))
				}
				f.regs[i] = 0
			}
		}
	}
	p.save(&local)
	l.frames[k] = local.frameID
	return local.frameID
}

func (s *image) laneKey(index int) word {
	l := s.indexed
	t := s.actors[l.first+index]
	var buf [24]word
	values := append(buf[:0], s.relative(t, index), flag(t.started), t.wake, s.str(t.gate), t.mutex, t.cond, t.signal, word(t.variants))
	for _, column := range l.columns {
		for j := range column.size {
			values = append(values, s.load(column.base+word(index)*column.size+j))
		}
	}
	return s.pack(values...)
}

func (s *image) orbitKey(skip *uint64) []byte {
	l := s.indexed
	if len(s.objects) != s.fixed || len(s.timers) > 0 || s.failure != "" {
		return nil
	}
	var buf [64]word
	keys := buf[:0]
	for i := range l.n {
		key := s.laneKey(i)
		if skip != nil && slices.Contains(keys, key) {
			*skip |= 1 << (l.first + i)
		}
		keys = append(keys, key)
	}
	slices.Sort(keys)
	var memory [128]word
	shared := memory[:0]
	for i, t := range s.actors {
		if i < l.first || i >= l.first+l.n {
			shared = append(shared, t.frameID, flag(t.started), t.wake, s.str(t.gate), t.mutex, t.cond, t.signal, word(t.variants))
		}
	}
	shared = append(shared, s.now)
	for _, addr := range l.shared {
		shared = append(shared, s.load(addr))
	}
	return s.key(append(keys, s.pack(shared...)))
}

func (p *program) indexedReduction(m *schedtest.Machine[State]) {
	l := p.indexed
	p.findCaptures(p.images[m.Initial])
	m.Canonical = func(id State) State {
		p.mu.Lock()
		defer p.mu.Unlock()
		key := p.images[id].orbitKey(nil)
		if key == nil {
			return id
		}
		if canon, ok := l.classes[string(key)]; ok {
			return canon
		}
		p.retained += int64(len(key))
		l.classes[string(key)] = id
		return id
	}
	m.Representative = func(state State, id int) bool {
		i := id - l.first
		if i <= 0 || i >= l.n {
			return true
		}
		p.mu.Lock()
		defer p.mu.Unlock()
		s := p.images[state]
		if len(s.objects) != p.fixed || len(s.timers) > 0 {
			return true
		}
		key := s.laneKey(i)
		for j := range i {
			if key == s.laneKey(j) {
				return false
			}
		}
		return true
	}

	*m = m.Interchangeable(l.first, l.n)
	m.BindSymmetricWalk(p.laneWalk)
}

// Only the recursion path needs runnable images. Intern the sorted lane
// keys separately so a back edge never changes the active actor numbering.
func (p *program) laneWalk() schedtest.Machine[State] {
	type entry struct {
		s    *image
		skip uint64
		key  State
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	path := []entry{{s: p.images[0]}}
	path[0].s.orbitKey(&path[0].skip)
	seen := map[string]State{}
	var bytes int64
	m := schedtest.Machine[State]{Actors: len(path[0].s.actors)}
	m.Resume = func(d State, c schedtest.Choice) State {
		p.mu.Lock()
		defer p.mu.Unlock()
		n := path[d].s.fork(c.Actor)
		n.advance(c)
		for _, tmp := range p.indexed.scratch {
			for j := range tmp.size {
				n.store(tmp.base+j, 0)
			}
		}
		raw := n.snapshot()
		e := entry{s: n}
		key := n.orbitKey(&e.skip)
		if key == nil {
			key = raw
		}
		id, ok := seen[string(key)]
		if !ok {
			id = State(len(seen))
			seen[string(key)] = id
			bytes += int64(len(key))
		}
		e.key = id
		path = append(path[:d+1], e)
		return d + 1
	}
	m.Canonical = func(d State) State { return path[d].key }
	m.Representative = func(d State, i int) bool { return path[d].skip&(1<<i) == 0 }
	m.Offer = func(d State, i int) (string, int) { p.mu.Lock(); defer p.mu.Unlock(); return path[d].s.offer(i) }
	m.Check = func(d State) error { return path[d].s.checkError() }
	m.Terminal = func(d State) error { return path[d].s.terminal() }
	m.StorageBytes = func() int64 { p.mu.Lock(); defer p.mu.Unlock(); return p.retained + bytes }
	if p.timed {
		m.Delay = func(d State) time.Duration { return path[d].s.delay() }
	}
	return m
}
