package schedtest

import (
	"go/types"
	"slices"
	"testing"
)

func TestActorIdentity(t *testing.T) {
	p := &program{actorIDs: make(map[actorKey]uint32)}
	actors := []thread{
		{}, {frameID: 1}, {frameID: 1, mutex: 17}, {frameID: 1, cond: 17},
		{frameID: 1, signal: 17}, {frameID: 1, join: 17}, {frameID: 2, mutex: 17},
	}
	for i := range actors {
		if got := p.actorID(&actors[i]); int(got) != i {
			t.Fatalf("actor %d merged with %d", i, got)
		}
	}
	// A notification changes cond but keeps the saved stack.
	waiting := actors[3]
	waiting.cond = 0
	if got := p.actorID(&waiting); got != 1 || p.savedActors[3].cond != 17 {
		t.Fatal(got)
	}
}

// Decoding into a reused view must restore every part of the key, even
// when timer counts shrink and a waiter changes without moving its PC.
func TestSnapshotViews(t *testing.T) {
	p := &program{
		actorCount:    2,
		actorIDs:      make(map[actorKey]uint32),
		strings:       make(map[string]int64),
		objectLayouts: map[int64][]object{0: {{base: 1, size: 2}}},
		fixed:         1,
		layouts:       make(map[types.Type]int64),
		values:        [][]int64{nil},
		tuples:        make(map[string]int64),
		pages:         make(map[page]int64),
	}
	p.intern(page{})
	p.str("")
	state := &image{
		program: p, objects: p.objectLayouts[0], size: 320, now: 1 << 40,
		actors: []thread{{frameID: 300, cond: 64, mutex: 18, join: 10}, {}},
		timers: []timer{{callback: 700, due: 1 << 47, handle: 11, period: 518, ctx: 9}, {due: 1, handle: 20}},
	}
	state.store(1, 13)
	state.store(310, 27)
	first := state.freeze()
	next := state.fork(-1)
	next.actors[0].cond = 0
	next.actors[1] = thread{frameID: 500, signal: 64}
	next.timers = nil
	next.store(310, 0)
	second := next.freeze()
	next.objects = append(next.objects, object{base: 320, size: 1, elem: types.Typ[types.Int]})
	next.size++
	next.failure = "failed"
	next.violation = true
	third := next.freeze()
	for _, id := range []ModelState{first, second, third, first, third, second, first} {
		s := p.view(id)
		objects, size := 1, int64(320)
		if id == third {
			objects, size = 2, 321
		}
		if len(s.objects) != objects || s.size != size || s.load(1) != 13 || s.now != 1<<40 {
			t.Fatal(id, "lost heap or clock")
		}
		if id == first {
			if s.load(310) != 27 || s.actors[0].cond != 64 || !slices.Equal(s.timers, state.timers) {
				t.Fatal(id, "lost timer or wait")
			}
		} else if s.load(310) != 0 || s.actors[0].cond != 0 || s.actors[1].signal != 64 || len(s.timers) != 0 {
			t.Fatal(id, "stale state")
		}
		if (id == third) != s.violation || (id == third) != (s.failure == "failed") {
			t.Fatal(id, "wrong failure")
		}
		if got := s.fork(-1).freeze(); got != id {
			t.Fatal(id, got)
		}
	}
	if len(p.copies) != 0 || p.states.count != 3 || len(p.savedActors) != 4 {
		t.Fatal("unexpected snapshot retention")
	}
}

func TestSavedLocals(t *testing.T) {
	p := &program{
		layouts:      make(map[types.Type]int64),
		localLayouts: make(map[int64][]object),
		tuples:       make(map[string]int64),
		values:       [][]int64{nil},
	}
	var w workspace
	x := object{0, 1, types.Typ[types.Int]}
	y := object{1, 1, types.Typ[types.Bool]}
	first := frame{locals: w.addLocal(0, nil, x)}
	id := p.saveLocals(&first)
	second := frame{locals: w.addLocal(0, slices.Clip(first.locals), y)}
	p.saveLocals(&second)
	replay := frame{locals: w.addLocal(0, nil, y)}
	if p.saveLocals(&replay) == id || first.locals[0] != x || !slices.Equal(second.locals, []object{x, y}) {
		t.Fatal("workspace changed a saved layout")
	}
	replay.locals = w.addLocal(0, nil, x)
	if p.saveLocals(&replay) != id {
		t.Fatal("identical local layouts did not merge")
	}
}

func TestObjectBufferReuse(t *testing.T) {
	fixed := []object{{1, 1, types.Typ[types.Int]}}
	p := &program{
		fixed: 1, fixedEnd: 2,
		objectLayouts: map[int64][]object{0: fixed},
		layouts:       make(map[types.Type]int64),
		tuples:        make(map[string]int64),
		values:        [][]int64{nil},
		pages:         make(map[page]int64),
	}
	p.intern(page{})
	root := &image{program: p, objects: fixed, size: 2}
	var w workspace
	first := new(image)
	w.fork(first, root)
	v := Executor{image: first, work: &w}
	v.allocate(3, types.Typ[types.Int])
	first.failure = "keep allocation for diagnostics"
	layout := first.collect()

	second := new(image)
	w.fork(second, root)
	v.image = second
	v.allocate(2, types.Typ[types.Bool])
	if second.collect() != 0 || !slices.Equal(second.objects, fixed) {
		t.Fatal("dead object retained")
	}
	if first.objects[1].size != 3 || !slices.Equal(first.objects, p.objectLayouts[layout]) {
		t.Fatal("workspace changed a saved allocation")
	}
}

func TestSnapshotChunks(t *testing.T) {
	p := &program{
		strings: make(map[string]int64),
	}
	s := &image{program: p}
	const count = 2*snapshotChunk + 1
	for i := range count {
		s.now = int64(i)
		if got := s.freeze(); int(got) != i {
			t.Fatalf("snapshot %d got ID %d", i, got)
		}
	}
	for i := count - 1; i >= 0; i-- {
		id := ModelState(i)
		v := p.view(id)
		if v.now != int64(i) || v.freeze() != id {
			t.Fatalf("snapshot %d changed after growing the index", i)
		}
	}
}

func TestSnapshotIndexCollisions(t *testing.T) {
	var index snapshotIndex
	// Force one probe sequence to wrap around the table on every resize.
	const hash = ^uint32(0)
	var buf [2]byte
	const n = 4*snapshotChunk + 1
	for i := range n {
		buf = [2]byte{byte(i), byte(i >> 8)}
		if id, added := index.intern(buf[:], hash); !added || int(id) != i {
			t.Fatalf("insert %d returned %d, %v", i, id, added)
		}
		if id, added := index.intern([]byte{0, 0}, hash); added || id != 0 {
			t.Fatalf("lookup of first key after %d returned %d, %v", i, id, added)
		}
	}
	for i := range n {
		key := []byte{byte(i), byte(i >> 8)}
		if id, added := index.intern(key, hash); added || int(id) != i {
			t.Fatalf("lookup %d returned %d, %v", i, id, added)
		}
	}
}

func TestSnapshotIndexZeroHash(t *testing.T) {
	var index snapshotIndex
	for i, key := range [][]byte{nil, {0}, make([]byte, 1<<17)} {
		if id, added := index.intern(key, 0); !added || int(id) != i {
			t.Fatal(id, added)
		}
		if id, added := index.intern(key, 0); added || int(id) != i {
			t.Fatal(id, added)
		}
	}
}

func TestSuspendedOperand(t *testing.T) {
	l := registerLayout{slots: []int{1, 3, 7, 9, 10, 14}, base: []int64{5, 6, 7, 8, 9, 10}}
	for _, data := range [][]int64{l.base, {0, 20, 4, 0}, {11, 12, 13, 14, 15, 16}} {
		regs := l.restore(data, 15)
		for _, i := range l.slots {
			if got := l.read(data, i); got != regs[i] {
				t.Fatalf("register %d got %d want %d", i, got, regs[i])
			}
		}
	}
}

// TestDecodeTrailingBytes checks that decode rejects a key with data past
// the last timer.
func TestDecodeTrailingBytes(t *testing.T) {
	p := &program{objectLayouts: map[int64][]object{}, text: []string{""}, savedActors: []thread{{}}, actorCount: 1}
	key := []byte{0, 0, 0, 0, 1, 0, 0, 0}
	var s image
	s.decode(p, key)
	defer func() {
		if recover() == nil {
			t.Fatal("accepted trailing bytes")
		}
	}()
	s.decode(p, append(key, 0))
}
