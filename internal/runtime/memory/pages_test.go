package memory

import (
	"slices"
	"testing"
)

// TestSiblingPages checks that committing sibling pages in different orders
// interns the same tree.
func TestSiblingPages(t *testing.T) {
	var want []page
	for start := range 5 {
		p := &Store{}
		p.Init()
		var s Image
		for j := range 5 {
			i := int64(1 + (j+start)%5)
			s.Store(p, i*16, i+30)
		}
		s.Commit(p)
		// Zero page, five leaves and one parent.
		if p.Len() != 7 {
			t.Fatal(p.Len())
		}
		if start == 0 {
			want = p.blocks[0]
		}
		if !slices.Equal(p.blocks[0], want) {
			t.Fatal("unstable page IDs")
		}
	}
}

// TestPageStorage checks the size of the first allocation and page identity
// across chunks on small and large heaps.
func TestPageStorage(t *testing.T) {
	var p Store
	p.Init()
	if n := cap(p.blocks[0]); n > 128 {
		t.Fatalf("reserved %d pages for an empty heap", n)
	}
	for i := range int64(3 * pageChunk) {
		if id := p.intern(page{i}); id != i || *p.blocks.at(i) != (page{i}) {
			t.Fatal(i, id)
		}
	}
}

// TestPageDuplicate checks that a hit at the growth threshold leaves the
// table alone.
func TestPageDuplicate(t *testing.T) {
	var p Store
	p.Init()
	n := len(p.pages.slots)
	for p.pages.count < n*3/4 {
		p.intern(page{int64(p.pages.count)})
	}
	if id := p.intern(page{}); id != 0 || len(p.pages.slots) != n {
		t.Fatal(id, n, len(p.pages.slots))
	}
}

func TestPageSparseWrite(t *testing.T) {
	p := new(Store)
	p.Init()
	var s Image
	s.Store(p, MaxWords-1, 42)
	if len(s.writes.dirty) > 1024 {
		t.Fatalf("a sparse write needs %d table entries", len(s.writes.dirty))
	}
	if got := s.Load(p, MaxWords-1); got != 42 {
		t.Fatal(got)
	}
	s.Discard(p)
	s.Store(p, 16, 1)
	if got := s.Load(p, MaxWords-1); got != 0 {
		t.Fatal(got)
	}
}

// Snapshot keys have to distinguish the separate first page, the tree
// and its height. An address above the current root reads as zero.
func TestImageKey(t *testing.T) {
	var p Store
	var s Image
	retained := p.Init()
	for _, addr := range []int64{0, 15, 16, 255, 256, 4095, 4096, MaxWords - 1} {
		s.Store(&p, addr, addr+1)
		retained += s.Commit(&p)
		if got := Restore(s.Key()); got != s || got.Load(&p, addr) != addr+1 {
			t.Fatalf("restore at %d got %+v, want %+v", addr, got, s)
		}
		sibling := s
		sibling.Store(&p, addr, 0)
		sibling.Store(&p, addr, addr+1)
		if sibling.Commit(&p) != 0 || sibling != s {
			t.Fatalf("restoring %d allocated a duplicate page", addr)
		}
	}
	if retained != int64(p.Len())*pageBytes {
		t.Fatalf("retained %d bytes for %d pages", retained, p.Len())
	}
}

// Diff reuses its output across comparisons, including ones whose trees
// extend beyond the prefix used by the caller.
func TestImageDiff(t *testing.T) {
	var p Store
	p.Init()
	var parent Image
	parent.Store(&p, MaxWords-1, 1)
	parent.Commit(&p)
	child := parent
	child.Store(&p, 1, 1)
	child.Store(&p, 35, 3)
	child.Store(&p, MaxWords-1, 2)
	out := make([]bool, 4)
	check := func(a, b *Image, want ...bool) {
		t.Helper()
		a.Diff(&p, b, out)
		if !slices.Equal(out, want) {
			t.Fatalf("Diff got %v, want %v", out, want)
		}
	}
	check(&child, &parent, true, true, true, true)
	check(&parent, &child, true, true, true, true)
	child.Commit(&p)
	check(&child, &parent, true, false, true, false)
	check(&parent, &parent, false, false, false, false)
	check(&child, &Image{}, true, true, true, true)
	child.Store(&p, 1, 0)
	child.Discard(&p)
	sibling := parent
	sibling.Store(&p, 17, 7)
	sibling.Commit(&p)
	check(&child, &sibling, true, true, true, false)
}
