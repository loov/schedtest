// Package memory stores snapshots of a word-addressed heap. Snapshots
// share immutable pages and copy each page on its first write in a step.
package memory

import (
	"hash/maphash"
	"math"
	"reflect"
	"slices"

	"github.com/loov/schedtest/internal/modelruntime"
)

// MaxWords is the default heap size and the limit for a single value.
// A search can configure a larger heap. PageShift maps words to pages.
const (
	MaxWords  = 1 << 20
	PageShift = 4
	pageWords = 1 << PageShift
	pageMask  = pageWords - 1
)

// Store owns all pages for one search. The caller serializes access.
type Store struct {
	pages  pageIndex
	blocks pageStore
	spare  *pageWrites
}

// Image is a view into a Store. Copy a committed Image by value to fork
// a transition. The zero Image reads as all zeroes after Store.Init.
type Image struct {
	first, root uint32
	shift       uint8
	writes      *pageWrites
}

// Init reserves page zero and returns the number of bytes retained.
func (p *Store) Init() int64 {
	if p.Len() != 0 {
		return 0
	}
	p.intern(page{})
	return pageBytes
}

var pageBytes = int64(reflect.TypeFor[page]().Size() + reflect.TypeFor[pageSlot]().Size())

// Len counts distinct pages, including the zero page.
func (p *Store) Len() int { return p.pages.count }

// Key identifies a committed image within its Store. The heap size
// limit leaves five bits sufficient for the height of the radix tree.
func (s Image) Key() (first, root int64) {
	return int64(s.first), int64(s.root)<<5 | int64(s.shift)
}

// Restore recovers an image from its Key in the same Store.
func Restore(first, root int64) Image {
	return Image{first: uint32(first), root: uint32(root >> 5), shift: uint8(root & 31)}
}

// Pending reports whether copying the image would share mutable pages.
func (s *Image) Pending() bool { return s.writes != nil }

// page holds words in a sparse radix tree. A transition owns its dirty
// pages and shares unchanged subtrees with its parent.
type page [pageWords]int64

// Allocate page pointers in groups so one distant write needs only a
// small index, while lookups on every read still avoid hashing.
const dirtyGroup = 64

type dirtyPages [dirtyGroup]*page

// pageWrites belongs to one unsealed image. Once the tree holds copies of
// the changed pages, the next transition can reuse the index and buffers.
type pageWrites struct {
	first    page
	hasFirst bool
	dirty    []*dirtyPages
	touched  []int64 // base addresses of changed pages
	pages    []*page
}

func (w *pageWrites) page(index int64) *page {
	i := index / dirtyGroup
	if i >= int64(len(w.dirty)) || w.dirty[i] == nil {
		return nil
	}
	return w.dirty[i][index%dirtyGroup]
}

func (s *Image) beginWrites(p *Store) *pageWrites {
	if s.writes == nil {
		s.writes, p.spare = p.spare, nil
		if s.writes == nil {
			s.writes = new(pageWrites)
		}
	}
	return s.writes
}

// Discard releases the private pages without changing the committed image.
func (s *Image) Discard(p *Store) {
	if w := s.writes; w != nil {
		w.hasFirst = false
		for _, addr := range w.touched {
			i := addr >> PageShift
			w.dirty[i/dirtyGroup][i%dirtyGroup] = nil
		}
		w.touched = w.touched[:0]
		p.spare, s.writes = w, nil
	}
}

// intern assigns equal pages the same ID so their parents can share them.
func (p *Store) intern(data page) int64 {
	t := &p.pages
	if len(t.slots) == 0 {
		t.grow()
	}
	hash := uint32(maphash.Comparable(pageSeed, data)) | 1
	mask := len(t.slots) - 1
	i := int(hash) & mask
	for ; t.slots[i].hash != 0; i = (i + 1) & mask {
		if t.slots[i].hash == hash && *p.blocks.at(int64(t.slots[i].id)) == data {
			return int64(t.slots[i].id)
		}
	}
	if t.count >= len(t.slots)/4*3 {
		t.grow()
		i = t.empty(hash)
	}
	id := t.count
	if uint64(id) > math.MaxUint32 {
		panic(modelruntime.Limitation("too many model pages"))
	}
	p.blocks.add(data)
	t.slots[i] = pageSlot{hash, uint32(id)}
	t.count++
	return int64(id)
}

var pageSeed = maphash.MakeSeed()

// pageIndex finds interned pages by content. Its slots point into
// Store.blocks, so each page is stored once.
type pageIndex struct {
	slots []pageSlot
	count int
}

type pageSlot struct {
	hash uint32 // zero marks an empty slot
	id   uint32
}

func (t *pageIndex) grow() {
	old := t.slots
	t.slots = make([]pageSlot, max(16, 2*len(old)))
	for _, slot := range old {
		if slot.hash != 0 {
			t.slots[t.empty(slot.hash)] = slot
		}
	}
}

// empty returns the insertion slot for a page known to be absent.
func (t *pageIndex) empty(hash uint32) int {
	mask := len(t.slots) - 1
	i := int(hash) & mask
	for t.slots[i].hash != 0 {
		i = (i + 1) & mask
	}
	return i
}

// firstPage bypasses the tree for scalar loads in small heaps.
func (s *Image) firstPage(p *Store) *page {
	if s.writes != nil && s.writes.hasFirst {
		return &s.writes.first
	}
	return p.blocks.at(int64(s.first))
}

// pageAt resolves an address above the first page, preferring pending writes.
func (s *Image) pageAt(p *Store, addr int64) *page {
	if w := s.writes; w != nil {
		if b := w.page(addr >> PageShift); b != nil {
			return b
		}
	}
	// Pages above the current root read as zero.
	if addr>>(s.shift+PageShift) != 0 {
		return p.blocks.at(0)
	}
	id := int64(s.root)
	for shift := s.shift; shift > 0 && id != 0; shift -= PageShift {
		id = p.blocks.at(id)[addr>>shift&pageMask]
	}
	return p.blocks.at(id)
}

// Load reads a word, including any uncommitted changes.
func (s *Image) Load(p *Store, addr int64) int64 {
	if addr < pageWords {
		return s.firstPage(p)[addr]
	}
	return s.pageAt(p, addr)[addr&pageMask]
}

// Store writes a word in the transition's private pages.
func (s *Image) Store(p *Store, addr, x int64) {
	// Small worlds only touch the first page. Keep it outside the
	// tree to avoid building a path for every scalar write.
	w := s.beginWrites(p)
	if addr < pageWords {
		if !w.hasFirst {
			if p.blocks.at(int64(s.first))[addr] == x {
				return
			}
			w.first = *p.blocks.at(int64(s.first))
			w.hasFirst = true
		}
		w.first[addr] = x
		return
	}
	index := addr >> PageShift
	b := w.page(index)
	if b == nil {
		prev := s.pageAt(p, addr)
		if prev[addr&pageMask] == x {
			return
		}
		i := index / dirtyGroup
		if i >= int64(len(w.dirty)) {
			w.dirty = append(w.dirty, make([]*dirtyPages, i+1-int64(len(w.dirty)))...)
		}
		if w.dirty[i] == nil {
			w.dirty[i] = new(dirtyPages)
		}
		n := len(w.touched)
		if n == len(w.pages) {
			w.pages = append(w.pages, new(page))
		}
		b = w.pages[n]
		*b = *prev
		w.dirty[i][index%dirtyGroup] = b
		w.touched = append(w.touched, index<<PageShift)
	}
	b[addr&pageMask] = x
}

// span returns the words from addr to the next page boundary.
func (s *Image) span(p *Store, addr int64) []int64 {
	if addr < pageWords {
		return s.firstPage(p)[addr:]
	}
	return s.pageAt(p, addr)[addr&pageMask:]
}

// Read copies a contiguous range of words into dst.
func (s *Image) Read(p *Store, addr int64, dst []int64) {
	for len(dst) > 0 {
		n := copy(dst, s.span(p, addr))
		addr += int64(n)
		dst = dst[n:]
	}
}

// Write copies src into the heap and reports whether any words changed.
// Most pages of a large buffer stay in place during collection.
func (s *Image) Write(p *Store, addr int64, src []int64) bool {
	changed := false
	for len(src) > 0 {
		page := s.span(p, addr)
		n := min(len(page), len(src))
		if !slices.Equal(page[:n], src[:n]) {
			for i, x := range src[:n] {
				if page[i] != x {
					changed = true
					s.Store(p, addr+int64(i), x)
				}
			}
		}
		addr += int64(n)
		src = src[n:]
	}
	return changed
}

// replace commits siblings together so map iteration order cannot produce
// transient versions of their parent.
func (s *Image) replace(p *Store, id int64, shift int, addresses []int64) int64 {
	parent := *p.blocks.at(id)
	if shift == PageShift {
		// Each address names a distinct leaf under this parent.
		for _, addr := range addresses {
			index := addr >> PageShift
			parent[index&pageMask] = p.intern(*s.writes.page(index))
		}
		return p.intern(parent)
	}
	for len(addresses) > 0 {
		i := addresses[0] >> shift & pageMask
		end := 1
		for end < len(addresses) && addresses[end]>>shift&pageMask == i {
			end++
		}
		parent[i] = s.replace(p, parent[i], shift-PageShift, addresses[:end])
		addresses = addresses[end:]
	}
	return p.intern(parent)
}

// Commit merges dirty pages into a new root, leaving the parent intact.
// It returns the number of additional bytes retained by the store.
func (s *Image) Commit(p *Store) int64 {
	w := s.writes
	if w == nil {
		return 0
	}
	before := p.Len()
	if w.hasFirst {
		s.first = uint32(p.intern(w.first))
	}
	if len(w.touched) > 0 {
		addresses := w.touched
		slices.Sort(addresses)
		// Grow only far enough to reach the highest write. Removing
		// empty levels after a clear restores the original state key.
		high := addresses[len(addresses)-1]
		if s.shift == 0 {
			s.shift = PageShift
		}
		for high>>(s.shift+PageShift) != 0 {
			s.root = uint32(p.intern(page{int64(s.root)}))
			s.shift += PageShift
		}
		s.root = uint32(s.replace(p, int64(s.root), int(s.shift), addresses))
		for s.shift > PageShift {
			parent := p.blocks.at(int64(s.root))
			if !slices.Equal(parent[1:], p.blocks.at(0)[1:]) {
				break
			}
			s.root = uint32(parent[0])
			s.shift -= PageShift
		}
		if s.root == 0 {
			s.shift = 0
		}
	}
	s.Discard(p)
	return int64(p.Len()-before) * pageBytes
}

// pageStore holds interned pages in fixed chunks, so growing it never
// copies the pages already stored.
type pageStore [][]page

const pageChunk = 64 // 8 KiB even for a machine with just the zero page

func (b pageStore) at(id int64) *page { return &b[id/pageChunk][id%pageChunk] }

func (b *pageStore) add(data page) {
	if n := len(*b); n == 0 || len((*b)[n-1]) == pageChunk {
		*b = append(*b, make([]page, 0, pageChunk))
	}
	last := &(*b)[len(*b)-1]
	*last = append(*last, data)
}

// Diff marks pages in out that may differ between two images. If their
// trees have different heights or pending writes, mark all pages.
func (s *Image) Diff(p *Store, first *Image, out []bool) {
	if len(out) == 0 {
		return
	}
	if s.Pending() || first.Pending() || s.shift != first.shift {
		for i := range out {
			out[i] = true
		}
		return
	}
	clear(out)
	out[0] = s.first != first.first
	var walk func(a, b, at, shift int64)
	walk = func(a, b, at, shift int64) {
		switch {
		case a == b || at >= int64(len(out)):
		case shift == 0:
			out[at] = out[at] || at > 0
		default:
			x, y := p.blocks.at(a), p.blocks.at(b)
			for i := range x {
				walk(x[i], y[i], at<<PageShift|int64(i), shift-PageShift)
			}
		}
	}
	walk(int64(s.root), int64(first.root), 0, int64(s.shift))
}
