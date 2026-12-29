package schedtest

import (
	"go/types"
	"reflect"
	"slices"
	"testing"
	"unsafe"

	"golang.org/x/tools/go/ssa"
)

func TestActorIdentity(t *testing.T) {
	p := &program{actorIDs: make(map[actorKey]uint32)}
	actors := []thread{
		{}, {frameID: 1}, {frameID: 1, mutex: 17}, {frameID: 1, cond: 17},
		{frameID: 1, signal: 17}, {frameID: 1, join: 17}, {frameID: 2, mutex: 17},
		{frameID: 1, held: 17},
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

// savedInFrame lists the fields of a thread that save folds into frameID.
var savedInFrame = []string{"started", "builtin", "removing", "wake", "frames", "stack", "gate", "stopsTimer", "variants"}

// TestActorKey checks that the actor key and its word list cover every part
// of a thread. Snapshots, symmetry and cached steps all start from the key,
// so a field it misses merges actors that behave differently.
func TestActorKey(t *testing.T) {
	cached := []string{"savedKey", "savedID"}
	covered := 0
	for f := range reflect.TypeFor[thread]().Fields() {
		if slices.Contains(savedInFrame, f.Name) || slices.Contains(cached, f.Name) {
			continue
		}
		var a, b thread
		if f.Type.Kind() != reflect.Int64 {
			t.Fatalf("thread.%s is in neither the key nor the saved frame", f.Name)
		}
		*(*int64)(unsafe.Add(unsafe.Pointer(&b), f.Offset)) = 17
		if a.key() == b.key() || a.key().words() == b.key().words() || compareThreads(a, b) == 0 {
			t.Errorf("the key misses thread.%s", f.Name)
		}
		covered++
	}
	if n := reflect.TypeFor[actorKey]().NumField(); covered != n {
		t.Errorf("%d fields of actorKey, %d of thread", n, covered)
	}
}

// TestFrameKey checks that the ID of a saved continuation covers every part of
// a frame and the parts of a thread that the actor key leaves to it.
func TestFrameKey(t *testing.T) {
	layout := functionLayout{slots: map[ssa.Value]int{new(ssa.Parameter): 0}, live: [][]uint64{{1}, {1}}}
	first := &function{id: 1, functionLayout: layout, keep: make([]*registerLayout, 2)}
	second := &function{id: 2, functionLayout: layout, keep: make([]*registerLayout, 2)}
	continuation := func() thread {
		return thread{frames: []frame{{function: first, regs: []int64{0}, unwind: 1}}}
	}
	frames := map[string]func(f *frame){
		"function":   func(f *frame) { f.function = second },
		"pc":         func(f *frame) { f.pc = 1 },
		"regs":       func(f *frame) { f.regs[0] = 17 },
		"defers":     func(f *frame) { f.defers = []int64{17} },
		"base":       func(f *frame) { f.base = 17 },
		"locals":     func(f *frame) { f.locals = []object{{base: 17, size: 1, elem: types.Typ[types.Int]}} },
		"cas":        func(f *frame) { f.cas = 17 },
		"unwind":     func(f *frame) { f.unwind = 2 },
		"panicValue": func(f *frame) { f.panicValue = 17 },
		"panicText":  func(f *frame) { f.panicText = 17 },
	}
	threads := map[string]func(t *thread){
		"removing":   func(t *thread) { t.removing = true },
		"builtin":    func(t *thread) { t.builtin = true },
		"started":    func(t *thread) { t.started = true },
		"wake":       func(t *thread) { t.wake = 17 },
		"frames":     func(t *thread) { t.frames = append(t.frames, t.frames[0]) },
		"stack":      func(t *thread) { t.stack = []int64{17} },
		"gate":       func(t *thread) { t.gate = "gate" },
		"stopsTimer": func(t *thread) { t.stopsTimer = true },
		"variants":   func(t *thread) { t.variants = 17 },
	}
	p := &program{
		strings:       make(map[string]int64),
		tuples:        make(map[string]int64),
		values:        [][]int64{nil},
		layouts:       make(map[types.Type]int64),
		localLayouts:  make(map[int64][]object),
		continuations: make(map[int64][]frame),
		actorIDs:      make(map[actorKey]uint32),
	}
	p.str("")
	seen := make(map[int64]string)
	check := func(name string, a thread) {
		p.save(&a)
		if other, ok := seen[a.frameID]; ok {
			t.Errorf("%s has the ID of %s", name, other)
		}
		seen[a.frameID] = name
		id := p.actorID(&a)
		again := a.clone()
		again.savedID = 0
		p.save(&again)
		if again.savedID != id+1 || again.frameID != a.frameID || &again.frames[0] != &a.frames[0] {
			t.Errorf("%s did not reuse the saved continuation", name)
		}
	}
	check("the original", continuation())
	if _, ok := p.tuples[""]; ok {
		t.Fatal("interned an empty stack or defer list")
	}
	for f := range reflect.TypeFor[frame]().Fields() {
		change := frames[f.Name]
		if change == nil {
			t.Errorf("no test for frame.%s", f.Name)
			continue
		}
		a := continuation()
		change(&a.frames[0])
		check("frame."+f.Name, a)
	}
	for _, name := range savedInFrame {
		a := continuation()
		threads[name](&a)
		check("thread."+name, a)
	}

	// Two callers can suspend in the same helper. A wait can also
	// change without changing either frame.
	caller := func(x int64) thread {
		a := continuation()
		a.frames = append([]frame{{function: second, regs: []int64{x}}}, a.frames...)
		p.save(&a)
		return a
	}
	a := caller(1)
	id := p.actorID(&a)
	b := caller(2)
	if b.frameID == a.frameID || p.actorID(&b) == id {
		t.Fatal("merged callers with different live registers")
	}
	c := caller(1)
	if p.actorID(&c) != id {
		t.Fatal("lost the original caller after a cache miss")
	}
	d := caller(1)
	d.cond = 17
	if d.frameID != a.frameID || p.actorID(&d) == id {
		t.Fatal("lost the wait on a continuation hit")
	}
	e := caller(1)
	if p.actorID(&e) != id || p.savedActors[d.savedID-1].cond != 17 {
		t.Fatal("the waiter and the notified actor must remain distinct")
	}
}

// Decoding into a reused view must restore every part of the key, even
// when timer counts shrink and a waiter changes without moving its PC.
func TestSnapshotViews(t *testing.T) {
	p := &program{
		actorCount:    2,
		actorIDs:      make(map[actorKey]uint32),
		strings:       make(map[string]int64),
		objectLayouts: map[int64][]object{},
		fixed:         []object{{base: 1, size: 2}}, fixedEnd: 320,
		layouts: make(map[types.Type]int64),
		values:  [][]int64{nil},
		tuples:  make(map[string]int64),
	}
	p.intern(page{})
	p.str("")
	state := &image{
		program: p, size: 320, now: 1 << 40,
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
	next.violation, next.limited, next.misused = true, true, true
	third := next.freeze()
	next.panicType = "int"
	typed := next.freeze()
	if typed == third || p.view(typed).panicType != "int" {
		t.Fatal("lost panic type")
	}

	for _, id := range []ModelState{first, second, third, first, third, second, first} {
		s := p.view(id)
		objects, size := 0, int64(320)
		if id == third {
			objects, size = 1, 321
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
		if s.panicType != "" || (id == third) != s.misused || (id == third) != s.violation || (id == third) != s.limited || (id == third) != (s.failure == "failed") {
			t.Fatal(id, "wrong failure")
		}
		if got := s.fork(-1).freeze(); got != id {
			t.Fatal(id, got)
		}
	}
	if len(p.copies) != 0 || p.states.count != 4 || len(p.savedActors) != 4 {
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
		fixed: fixed, fixedEnd: 2,
		objectLayouts: map[int64][]object{},
		layouts:       make(map[types.Type]int64),
		tuples:        make(map[string]int64),
		values:        [][]int64{nil},
	}
	p.intern(page{})
	root := &image{program: p, size: 2}
	var w workspace
	first := new(image)
	w.fork(first, root)
	v := Executor{image: first, work: &w}
	v.allocate(3, types.Typ[types.Int])
	first.failure = "keep allocation for diagnostics"
	layout := first.collect()
	if n := len(p.objectLayouts[layout]); n != 1 {
		t.Errorf("kept %d objects for one dynamic allocation", n)
	}

	second := new(image)
	w.fork(second, root)
	v.image = second
	v.allocate(2, types.Typ[types.Bool])
	if second.collect() != 0 || len(second.objects) != 0 || !slices.Equal(second.fixed, fixed) {
		t.Fatal("dead object retained")
	}
	if second.moved {
		t.Fatal("dropping an object of the same step moved an address")
	}
	// The next step drops an object that an earlier one could have used.
	second.objects = []object{{2, 2, types.Typ[types.Bool]}}
	second.size, second.stepBase, second.heapTouched = 4, 4, true
	if second.collect(); !second.moved {
		t.Fatal("dropped object not reported")
	}
	if first.objects[0].size != 3 || !slices.Equal(first.objects, p.objectLayouts[layout]) {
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

// TestRestoredDefers mutates two depths as collection does. Neither a
// sibling nor a later restore may see a previous step's mutable list.
func TestRestoredDefers(t *testing.T) {
	fn := &function{keep: []*registerLayout{{}}}
	saved := thread{frameID: 1, frames: []frame{{function: fn, defers: []int64{1, 2}}, {function: fn, defers: []int64{3}}}}
	var w workspace
	if n := testing.AllocsPerRun(25, func() {
		active := saved
		w.restore(&active)
		outer, inner := active.frames[0].defers, active.frames[1].defers
		if outer[0] != 1 || inner[0] != 3 {
			t.Fatal("restore reused stale entries")
		}
		outer[0] = 4
		inner[0] = 5
		if outer[0] != 4 || saved.frames[0].defers[0] != 1 || saved.frames[1].defers[0] != 3 {
			t.Fatal("shared deferred call storage")
		}
	}); n != 0 {
		t.Errorf("restoring defers allocates %v times", n)
	}
}

func TestCompletedActors(t *testing.T) {
	s := image{actors: make([]thread, 16)}
	if n := testing.AllocsPerRun(25, func() {
		if err := s.terminal(); err != nil {
			t.Fatal(err)
		}
	}); n != 0 {
		t.Errorf("checking completed actors allocates %v times", n)
	}
	s.actors[5].frames = []frame{{}}
	if err, ok := s.terminal().(Deadlock); !ok || err != 5 {
		t.Fatalf("expected deadlock on actor 5, got %v", err)
	}
}

// TestObjectAt checks interior addresses and gaps on both sides of the
// boundary between setup and moving objects.
func TestObjectAt(t *testing.T) {
	s := &image{program: &program{fixedEnd: 12, fixed: []object{{base: 1, size: 2}, {base: 7, size: 4}}}, objects: []object{{base: 12, size: 3}, {base: 17, size: 1}}}
	for addr := range int64(20) {
		var want *object
		for _, objects := range [][]object{s.fixed, s.objects} {
			for i := range objects {
				o := &objects[i]
				if addr >= o.base && addr < o.base+o.size {
					want = o
				}
			}
		}
		if got := s.objectAt(addr); got != want {
			t.Fatalf("address %d found %v, want %v", addr, got, want)
		}
	}
}

// TestResumeAllocations replays a normal actor step. No timer or
// propagation iterator should need to capture the choice on this path.
func TestResumeAllocations(t *testing.T) {
	m, err := Compile(func(s *Scenario) {
		s.Go("actor", func(a *Actor) { a.Step("pause") })
	})
	if err != nil {
		t.Fatal(err)
	}
	label, n := m.Offer(m.Initial, 0)
	if n != 1 {
		t.Fatal(label, n)
	}
	c := Choice{Actor: 0, Label: label}
	next := m.Resume(m.Initial, c)
	if next == m.Initial {
		t.Fatal("actor did not advance")
	}
	if allocs := testing.AllocsPerRun(25, func() {
		if m.Resume(m.Initial, c) != next {
			t.Fatal("unstable replay")
		}
	}); allocs != 0 {
		t.Fatalf("warm Resume allocated %g times", allocs)
	}
}
