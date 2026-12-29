package schedtest

import (
	"context"
	"go/types"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// TestPageRollback checks that undoing a write restores the original page root
// and leaves the parent untouched.
func TestPageRollback(t *testing.T) {
	p := &program{}
	p.intern(page{})
	s := &image{program: p}
	rng := rand.New(rand.NewPCG(1234, 5678))
	for range 20 {
		n := s.fork(-1)
		data := map[int64]int64{}
		for range 50 {
			i := int64(rng.IntN(maxWords))
			data[i] = rng.Int64()
			n.store(i, data[i])
		}
		n.commitPages()
		for i, x := range data {
			if s.load(i) != 0 || n.load(i) != x {
				t.Fatalf("address %d", i)
			}
			n.store(i, 0)
		}
		n.commitPages()
		if n.root != s.root || n.shift != s.shift {
			t.Fatal("zero pages survived rollback")
		}
	}
}

// TestSiblingPages checks that committing sibling pages in different orders
// interns the same tree.
func TestSiblingPages(t *testing.T) {
	var want []page
	for start := range 5 {
		p := &program{}
		p.intern(page{})
		s := &image{program: p}
		for j := range 5 {
			i := int64(1 + (j+start)%5)
			s.store(i*16, i+30)
		}
		s.commitPages()
		// Zero page, five leaves and one parent.
		if p.blocks.len() != 7 {
			t.Fatal(p.blocks.len())
		}
		if start == 0 {
			want = p.blocks[0]
		}
		if !slices.Equal(p.blocks[0], want) {
			t.Fatal("unstable page IDs")
		}
	}
}

func TestSmallRegisterSnapshots(t *testing.T) {
	for n := 0; n <= 6; n++ {
		p := &program{values: [][]int64{nil}, tuples: map[string]int64{}}
		var live uint64
		regs := make([]int64, n*2)
		for i := range n {
			live |= 1 << (2*i + 1)
			regs[2*i+1] = int64(i + 1)
		}
		fn := &function{keep: make([]*registerLayout, 1)}
		fn.live = [][]uint64{{live}}
		save := func() int64 {
			id := p.saveRegisters(&frame{function: fn, regs: slices.Clone(regs)})
			if got := fn.keep[0].restore(p.values[id], len(regs)); !slices.Equal(got, regs) {
				t.Fatal(n, got, regs)
			}
			return id
		}
		base := save()
		if n == 0 && len(p.tuples) != 0 {
			t.Fatal("interned an empty register file")
		}
		for i := range n {
			regs[2*i+1] *= -1
			if save() == base {
				t.Fatal(n, i, "merged different registers")
			}
			regs[2*i+1] *= -1
		}
		p.scratch = nil
		if save() != base || len(p.scratch) != 0 {
			t.Fatal(n, "repacked unchanged registers")
		}
	}
}

// TestRegisterSnapshots round-trips sparse and dense changes to a gate's live
// registers.
func TestRegisterSnapshots(t *testing.T) {
	p := &program{values: [][]int64{nil}, tuples: map[string]int64{}}
	fn := &function{keep: make([]*registerLayout, 1)}
	fn.live = [][]uint64{{0xff << 1}}
	save := func(values ...int64) int64 {
		input := append([]int64{123}, values...)
		id := p.saveRegisters(&frame{function: fn, regs: input})
		got := fn.keep[0].restore(p.values[id], len(input))
		if got[0] != 0 || !slices.Equal(got[1:], values) {
			t.Fatal(got, values)
		}
		return id
	}
	base := save(1, 2, 3, 4, 5, 6, 7, 8)
	p.scratch = nil
	if save(1, 2, 3, 4, 5, 6, 7, 8) != base || len(p.scratch) != 0 {
		t.Fatal("repacked unchanged registers")
	}
	diff := save(1, 2, 3, 0, 5, 6, 7, 8)
	dense := save(8, 7, 6, 5, 4, 3, 2, 1)
	if len(p.values[diff]) != 2 || len(p.values[dense]) != 8 || save(1, 2, 3, 4, 5, 6, 7, 8) != base {
		t.Fatal(p.values)
	}
}

// BenchmarkSmallHeap measures the cost of changing and committing a single
// heap word.
func BenchmarkSmallHeap(b *testing.B) {
	p := &program{}
	p.intern(page{})
	s := &image{program: p}
	for b.Loop() {
		s.store(31, (s.load(31)+1)%256)
		s.commitPages()
	}
	b.ReportMetric(float64(p.blocks.len()), "pages")
}

// TestRootHeight checks that growing the page tree preserves low addresses and
// isolates the parent.
func TestRootHeight(t *testing.T) {
	p := &program{}
	p.intern(page{})
	s := &image{program: p}
	s.store(17, 9)
	s.commitPages()
	root := s.root
	for _, addr := range []int64{273, 4113, 65553, maxWords - 1} {
		child := s.fork(-1)
		if child.load(addr) != 0 {
			t.Fatal("high address aliases a low page", addr)
		}
		child.store(addr, 1)
		child.commitPages()
		if child.load(17) != 9 || child.load(addr) != 1 || s.load(addr) != 0 {
			t.Fatal(addr)
		}
		child.store(addr, 0)
		child.commitPages()
		if child.root != root || child.shift != s.shift {
			t.Fatal("failed to restore root", addr)
		}
	}
}

func TestPrivatePageWrites(t *testing.T) {
	p := &program{}
	p.intern(page{})
	root := &image{program: p}
	left, right := root.fork(-1), root.fork(-1)
	for _, addr := range []int64{1, 17, 33, 65537} {
		left.store(addr, addr)
		right.store(addr, -addr)
	}
	left.commitPages()
	// Reuse left's buffers for a sibling while right still has pending writes.
	other := root.fork(-1)
	other.store(3, 10)
	other.store(19, 20)
	other.commitPages()
	right.commitPages()
	for _, addr := range []int64{1, 17, 33, 65537} {
		if root.load(addr) != 0 || left.load(addr) != addr || right.load(addr) != -addr || other.load(addr) != 0 {
			t.Fatalf("shared write at %d", addr)
		}
	}
	if other.load(3) != 10 || other.load(19) != 20 {
		t.Fatal("lost sibling writes")
	}
}

// Compare the collector's bulk copies with individual loads and stores.
// Spans can straddle the first page, dirty pages and missing tree nodes.
func TestCollectorCopies(t *testing.T) {
	p := &program{}
	p.intern(page{})
	root := &image{program: p}
	for i := int64(0); i < 1024; i += 5 {
		root.store(i, i+1)
	}
	root.commitPages()
	rng := rand.New(rand.NewPCG(1234, 5678))
	for _, flat := range []bool{false, true} {
		dst := root.fork(-1)
		ref := root.fork(-1)
		if flat {
			dst.flat = make([]int64, 1024)
			for i := range dst.flat {
				dst.flat[i] = root.load(int64(i))
			}
		}
		for i := range 200 {
			start := rng.IntN(1024)
			data := make([]int64, rng.IntN(1025-start))
			for j := range data {
				if rng.IntN(3) == 0 {
					data[j] = rng.Int64()
				}
			}
			dst.writeWords(int64(start), data)
			for j, x := range data {
				ref.store(int64(start+j), x)
			}
			if i%7 == 0 && !flat {
				dst.commitPages()
				ref.commitPages()
			}
			got := make([]int64, 1024)
			dst.readWords(0, got)
			for j, x := range got {
				if x != ref.load(int64(j)) || x != dst.load(int64(j)) {
					t.Fatalf("flat=%v iteration=%d address=%d", flat, i, j)
				}
			}
			dst.readWords(int64(start), data)
			if !slices.Equal(data, got[start:start+len(data)]) {
				t.Fatal("unaligned read")
			}
		}
	}
}

func TestTraceLayout(t *testing.T) {
	p := &program{traceLayouts: make(map[types.Type]traceLayout)}
	word := types.Typ[types.Int]
	field := func(name string, typ types.Type) *types.Var { return types.NewField(0, nil, name, typ, false) }
	item := types.NewStruct([]*types.Var{field("n", word), field("ptr", types.NewPointer(word)), field("tail", types.NewArray(word, 2))}, nil)
	arr := types.NewArray(item, 3)
	layout := p.traceLayout(arr)
	if layout.stride != 12 || len(layout.cells) != 3 {
		t.Fatal(layout)
	}
	for i, c := range layout.cells {
		if c.addr != int64(4*i+1) || c.kind != traceAddress {
			t.Fatal(layout)
		}
	}
	if again := p.traceLayout(arr); &again.cells[0] != &layout.cells[0] {
		t.Fatal("did not reuse layout")
	}
}

// A slice can stay in place while the allocation following it moves.
// Preserve both live aliases and clear unobservable spare capacity.
func TestCollectorKeepsLivePrefix(t *testing.T) {
	word := types.Typ[types.Int]
	for _, flat := range []bool{false, true} {
		p := &program{
			values: [][]int64{nil}, tuples: map[string]int64{},
			layouts: map[types.Type]int64{}, traceLayouts: map[types.Type]traceLayout{},
			objectLayouts: map[int64][]object{}, fixedEnd: 4,
			roots: []rootCell{{1, traceSliceLen, types.NewSlice(word)}, {2, traceSliceLen, types.NewSlice(word)}, {3, traceAddress, types.NewPointer(word)}},
		}
		p.intern(page{})
		s := &image{program: p, size: 53, objects: []object{{4, 32, word}, {36, 16, word}, {52, 1, word}}}
		if flat {
			s.flat = make([]int64, 53)
		}
		s.store(1, p.pack(4, 2, 32))
		s.store(2, p.pack(8, 7, 28))
		s.store(3, 52)
		for i := int64(4); i < 53; i++ {
			s.store(i, i)
		}
		s.collect()
		if s.size != 37 || s.load(3) != 36 || s.load(36) != 52 {
			t.Fatal("incorrect relocation")
		}
		for i := int64(4); i < 36; i++ {
			want := i
			if i >= 15 {
				want = 0
			}
			if got := s.load(i); got != want {
				t.Fatalf("flat=%t word %d got %d want %d", flat, i, got, want)
			}
		}
	}
}

// TestNilDeferAcrossGate checks that the collector keeps a deferred nil
// function until the deferred call panics.
func TestNilDeferAcrossGate(t *testing.T) {
	m, err := Compile(func(s *Scenario) {
		s.Go("a", func(a *Actor) {
			var f func()
			if a.Choose("c", 2) == 1 {
				f = func() {}
			}
			p := new(int)
			defer f()
			a.Step("x")
			*p = 1
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(Options{})
	if err == nil || !strings.Contains(err.Error(), "nil pointer dereference") {
		t.Fatal(err)
	}
}

// TestLayoutTypeIdentity checks that identical types written at two
// allocation sites give the heap the same layout.
func TestLayoutTypeIdentity(t *testing.T) {
	m, err := Compile(func(s *Scenario) {
		var p *[2]int
		s.Go("a", func(a *Actor) {
			if a.Choose("c", 2) == 0 {
				p = new([2]int)
			} else {
				p = new([2]int)
			}
			a.Step("x")
			p[0]++
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	s := m.Resume(m.Initial, Choice{Actor: 0})
	x := m.Resume(s, Choice{Actor: 0, Variant: 0})
	y := m.Resume(s, Choice{Actor: 0, Variant: 1})
	if x != y {
		t.Fatal("allocation site type distinguishes equal heaps", x, y)
	}
}

// TestBackingTypeIdentity checks the same for channel storage.
func TestBackingTypeIdentity(t *testing.T) {
	m, err := Compile(func(s *Scenario) {
		var c chan [2]int
		s.Go("a", func(a *Actor) {
			if a.Choose("c", 2) == 0 {
				c = make(chan [2]int, 1)
			} else {
				c = make(chan [2]int, 1)
			}
			a.Step("x")
			c <- [2]int{}
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	s := m.Resume(m.Initial, Choice{Actor: 0})
	x := m.Resume(s, Choice{Actor: 0, Variant: 0})
	y := m.Resume(s, Choice{Actor: 0, Variant: 1})
	if x != y {
		t.Fatal("allocation site type distinguishes equal channels", x, y)
	}
}

// valueContext is a context implemented by the scenario. Its field keeps a
// heap object reachable only through the context.
type valueContext struct {
	context.Context
	p *int
}

// TestBoxedParentContext checks that a context implemented by the
// scenario cannot become the parent of a built-in context. The collector
// traces a parent as a plain address and would not relocate a box.
func TestBoxedParentContext(t *testing.T) {
	m, err := Compile(func(s *Scenario) {
		s.Go("a", func(a *Actor) {
			ctx := context.WithValue(valueContext{context.Background(), new(int)}, valueContext{}, 1)
			a.Step("x")
			if ctx.Value(valueContext{}) != 1 {
				panic("lost value")
			}
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(Options{})
	if err == nil || !strings.Contains(err.Error(), "custom context parent is unsupported") {
		t.Fatal(err)
	}
}

// TestIteratorValues checks that a map iterator saved across a gate does
// not keep the map's values, which the collector would not relocate.
func TestIteratorValues(t *testing.T) {
	m, err := Compile(func(s *Scenario) {
		var junk *int
		s.Go("a", func(a *Actor) {
			if a.Choose("c", 2) == 0 {
				junk = new(int)
				junk = nil
			}
			m := map[int]*int{1: new(int)}
			for k := range m {
				a.Step("x")
				if k != 1 || junk != nil {
					panic("lost key")
				}
			}
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	s := m.Resume(m.Initial, Choice{Actor: 0})
	x := m.Resume(s, Choice{Actor: 0, Variant: 0})
	y := m.Resume(s, Choice{Actor: 0, Variant: 1})
	if x != y {
		t.Fatal("iterator kept stale map values", x, y)
	}
}

// TestForkUnsealed checks that a fork cannot share uncommitted pages with
// its parent.
func TestForkUnsealed(t *testing.T) {
	p := &program{}
	p.intern(page{})
	s := &image{program: p, size: 64}
	s.store(40, 1)
	for name, fork := range map[string]func(){
		"fork":      func() { s.fork(-1) },
		"workspace": func() { new(workspace).fork(new(image), s) },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Error(name, "shared uncommitted writes")
				}
			}()
			fork()
		}()
	}
	s.commitPages()
	n := s.fork(-1)
	n.store(40, 2)
	if s.load(40) != 1 {
		t.Fatal("child write reached parent")
	}
}

// TestWorkspaceForkPaged checks that a paged source does not leave the
// destination's old flat buffer behind.
func TestWorkspaceForkPaged(t *testing.T) {
	p := &program{}
	p.intern(page{})
	dst := &image{program: p, flat: make([]int64, 4)}
	new(workspace).fork(dst, &image{program: p})
	if dst.flat != nil {
		t.Fatal("paged fork became flat")
	}
}

// TestFrameRefsReplay checks that a saved frame follows its object when
// the collector moves it. While a waits, b takes one step, which records
// a's references, and then frees an object placed before a's, so the
// replay of those references must notice the move.
func TestFrameRefsReplay(t *testing.T) {
	m, err := Compile(func(s *Scenario) {
		s.Go("b", func(a *Actor) {
			q := new(int)
			*q = 1
			a.Step("one")
			*q = 2
			a.Step("two")
			*q = 3
		})
		s.Go("a", func(a *Actor) {
			p := new(int)
			*p = 7
			a.Step("x")
			if *p != 7 {
				panic("frame lost its object")
			}
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	s := m.Initial
	for _, actor := range []int{0, 1, 0, 0, 0, 1, 1} {
		s = m.Resume(s, Choice{Actor: actor})
		if err := m.Check(s); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.Terminal(s); err != nil {
		t.Fatal(err)
	}
}

// TestSuspendedCallOperand checks that a pointer passed to a blocked send
// stays live and moves with its object while the sender waits.
func TestSuspendedCallOperand(t *testing.T) {
	m, err := Compile(func(s *Scenario) {
		ch := make(chan *int)
		s.Go("a", func(a *Actor) {
			junk := new(int)
			*junk = 1
			p := new(int)
			*p = 5
			ch <- p
		})
		s.Go("b", func(a *Actor) {
			a.Step("x")
			if q := <-ch; *q != 5 {
				panic("send lost its operand")
			}
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Explore(Options{}); err != nil {
		t.Fatal(err)
	}
}

// TestPageStorage checks the size of the first allocation and page identity
// across chunks on small and large heaps.
func TestPageStorage(t *testing.T) {
	var p program
	p.intern(page{})
	if n := cap(p.blocks[0]); n > 128 {
		t.Fatalf("reserved %d pages for an empty heap", n)
	}
	for i := range int64(3 * pageChunk) {
		if id := p.intern(page{i}); id != i || *p.blocks.at(i) != (page{i}) {
			t.Fatal(i, id)
		}
	}
	m, err := (ModelConfig{Mode: ModelReference}).Compile(func(s *Scenario) { s.Go("actor", func(*Actor) {}) })
	if err != nil {
		t.Fatal(err)
	}
	if n := m.model.blocks.len(); n != 0 {
		t.Fatalf("reference heap has %d interned pages", n)
	}
}

// TestPageDuplicate checks that a hit at the growth threshold leaves the
// table alone.
func TestPageDuplicate(t *testing.T) {
	var p program
	p.intern(page{})
	n := len(p.pages.slots)
	for p.pages.count < n*3/4 {
		p.intern(page{int64(p.pages.count)})
	}
	if id := p.intern(page{}); id != 0 || len(p.pages.slots) != n {
		t.Fatal(id, n, len(p.pages.slots))
	}
}

// TestPageWritesReuse checks that a broad, sparse commit can reuse the
// buffers of the previous commit.
func TestPageWritesReuse(t *testing.T) {
	p := new(program)
	p.intern(page{})
	s := &image{program: p}
	write := func() {
		for i := int64(50); i > 0; i-- {
			addr := i * 10003
			s.store(addr, s.load(addr)^i)
		}
		s.commitPages()
	}
	write()
	if n := testing.AllocsPerRun(10, write); n != 0 {
		t.Fatalf("%.1f allocations per commit", n)
	}
}

func TestPageSparseWrite(t *testing.T) {
	p := new(program)
	p.intern(page{})
	s := &image{program: p}
	s.store(maxWords-1, 42)
	if len(s.writes.dirty) > 1024 {
		t.Fatalf("a sparse write needs %d table entries", len(s.writes.dirty))
	}
	if got := s.load(maxWords - 1); got != 42 {
		t.Fatal(got)
	}
	s.discardWrites()
	s.store(16, 1)
	if got := s.load(maxWords - 1); got != 0 {
		t.Fatal(got)
	}
}

// TestSetupRoots checks the roots shared by lane analysis and collection.
// Adjacent pointers can straddle the mask word boundary.
func TestSetupRoots(t *testing.T) {
	word := types.Typ[types.Int]
	p := &program{fixed: []object{{63, 2, types.NewPointer(word)}}, fixedEnd: 130, objectLayouts: map[int64][]object{}}
	s := &image{program: p, flat: make([]int64, 131), size: 131, objects: []object{{130, 1, word}}}
	a, b := s.setupRoots(), s.setupRoots()
	if len(a) != 2 || len(b) != 2 || &a[0] != &b[0] {
		t.Errorf("setup roots not shared")
	}
	s.collect()
	for _, addr := range []int64{62, 63, 64, 65, 129} {
		s.heapTouched = false
		s.store(addr, 1)
		if s.heapTouched != (addr == 63 || addr == 64) {
			t.Errorf("heapTouched at %d = %v", addr, s.heapTouched)
		}
	}
}

// TestRenameMap checks both the identity case and pointer keys that trade
// places while a value changes.
func TestRenameMap(t *testing.T) {
	p := &program{values: [][]int64{nil}, tuples: map[string]int64{}, traceLayouts: map[types.Type]traceLayout{}}
	s := &image{program: p}
	ptr := types.NewPointer(types.Typ[types.Int])
	b := &backing{kind: mapStorage, key: ptr, elem: ptr}
	id := p.pack(10, 30, 20, 40)
	g := s.visiting(func(addr, size int64) int64 { return addr })
	n := testing.AllocsPerRun(10, func() {
		if out, ok := s.renameMap(b, 0, id, nil, g); !ok || out != id {
			t.Fatal(out, ok)
		}
	})
	if n != 0 {
		t.Errorf("%.1f allocations for an unchanged map", n)
	}
	g.visit = func(addr, size int64) int64 {
		switch addr {
		case 10:
			return 20
		case 20:
			return 10
		case 30:
			return 50
		}
		return addr
	}
	want := p.pack(20, 50, 10, 40)
	if out, ok := s.renameMap(b, 0, id, nil, g); !ok || out != want || g.packed(b, id) != want {
		t.Fatal(p.values[out], ok)
	}
}

// TestTraceUnchanged checks that a large aggregate and set of held locks
// need no copies until a reference moves.
func TestTraceUnchanged(t *testing.T) {
	p := &program{values: [][]int64{nil}, tuples: map[string]int64{}, traceLayouts: map[types.Type]traceLayout{}}
	s := &image{program: p}
	ptr := types.NewPointer(types.Typ[types.Int])
	arr := types.NewArray(ptr, 9)
	var fields []*types.Var
	for range 9 {
		fields = append(fields, types.NewVar(0, nil, "", ptr))
	}
	tuple := types.NewTuple(fields...)
	id := p.pack(1, 2, 3, 4, 5, 6, 7, 8, 9)
	g := s.visiting(func(addr, size int64) int64 { return addr })
	check := func(want int64) {
		a := thread{held: id}
		g.waits(&a)
		if a.held != want || g.value(tuple, id) != want || g.value(arr, id) != want {
			t.Fatal("different trace", a.held, want)
		}
	}
	if n := testing.AllocsPerRun(10, func() { check(id) }); n != 0 {
		t.Errorf("%.1f allocations for unchanged references", n)
	}
	g.visit = func(addr, size int64) int64 {
		if addr == 9 {
			return 10
		}
		return addr
	}
	check(p.pack(1, 2, 3, 4, 5, 6, 7, 8, 10))
}

// TestOnceCapture keeps the wrappers alive after the initializers return
// or panic. Only the cached values still belong in the snapshot.
func TestOnceCapture(t *testing.T) {
	m, err := Compile(func(s *Scenario) {
		s.Go("once", func(a *Actor) {
			data := make([]int, 4096)
			data[0] = 42
			f := sync.OnceValue(func() int { return data[0] })
			g := sync.OnceValues(func() (int, int) { return data[0], 13 })
			h := sync.OnceFunc(func() { panic(data[0]) })
			for i := 0; i < 2; i++ {
				if x, y := g(); x != 42 || y != 13 || f() != 42 {
					panic("bad value")
				}
				func() {
					defer func() {
						if recover() != 42 {
							panic("bad panic")
						}
					}()
					h()
				}()
				a.Step("cached")
			}
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	state := m.Initial
	for cached := 0; cached < 2; {
		state = m.Resume(state, Choice{})
		if err := m.Check(state); err != nil {
			t.Fatal(err)
		}
		v := m.model.view(state)
		if len(v.actors[0].frames) == 0 {
			t.Fatal("did not reach both steps")
		}
		if v.actors[0].gate == "cached" {
			cached++
			if v.size >= 4096 {
				t.Fatalf("initializer still holds its slice (%d words)", v.size)
			}
		}
	}
}

func BenchmarkContextRegistration(b *testing.B) {
	for _, n := range []int{256, 1024} {
		b.Run(strconv.Itoa(n), func(b *testing.B) {
			for b.Loop() {
				p := &program{tuples: map[string]int64{}, values: [][]int64{nil}}
				s := &image{program: p, flat: []int64{}, now: 1}
				s.alloc(1)
				p.contextRoot = s.alloc(1)
				p.contextTail = s.alloc(1)
				v := Executor{image: s, mode: inSetup}
				for range n {
					v.newContext(backgroundContext, noDeadline, 0, 0)
				}
			}
		})
	}
}
