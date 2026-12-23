package schedtest

import (
	"hash/maphash"
	"math"
	"reflect"
	"slices"
)

// page holds 16 words in a sparse radix tree. A transition owns its dirty
// pages and shares unchanged subtrees with its parent.
type page [16]int64

const pageShift = 4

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

func (s *image) beginWrites() *pageWrites {
	if s.writes == nil {
		s.writes, s.spareWrites = s.spareWrites, nil
		if s.writes == nil {
			s.writes = new(pageWrites)
		}
	}
	return s.writes
}

func (s *image) discardWrites() {
	if w := s.writes; w != nil {
		w.hasFirst = false
		for _, addr := range w.touched {
			i := addr >> pageShift
			w.dirty[i/dirtyGroup][i%dirtyGroup] = nil
		}
		w.touched = w.touched[:0]
		s.spareWrites, s.writes = w, nil
	}
}

// intern assigns equal pages the same ID so their parents can share them.
func (p *program) intern(data page) int64 {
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
	id := p.blocks.len()
	if uint64(id) > math.MaxUint32 {
		panic(limitation("too many model pages"))
	}
	p.retained += int64(reflect.TypeFor[page]().Size()) + 8
	p.blocks.add(data)
	t.slots[i] = pageSlot{hash, uint32(id)}
	t.count++
	return int64(id)
}

var pageSeed = maphash.MakeSeed()

// pageIndex finds interned pages by content. Its slots point into
// program.blocks, so each page is stored once.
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

// pageAt resolves a word address to its page, preferring uncommitted changes.
func (s *image) pageAt(addr int64) *page {
	if addr < 16 {
		if s.writes != nil && s.writes.hasFirst {
			return &s.writes.first
		}
		return s.blocks.at(s.first)
	}
	if w := s.writes; w != nil {
		if b := w.page(addr >> pageShift); b != nil {
			return b
		}
	}
	// Pages above the current root read as zero.
	if addr>>(s.shift+pageShift) != 0 {
		return s.blocks.at(0)
	}
	id := s.root
	for shift := s.shift; shift > 0 && id != 0; shift -= pageShift {
		id = s.blocks.at(id)[addr>>shift&15]
	}
	return s.blocks.at(id)
}

// load reads a word from the active flat or paged heap.
func (s *image) load(addr int64) int64 {
	if s.flat != nil {
		return s.flat[addr]
	}
	return s.pageAt(addr)[addr&15]
}

// store writes a word to the flat heap or to the transition's private page.
func (s *image) store(addr, x int64) {
	if addr >= s.fixedEnd || addr/64 < int64(len(s.rootMask)) && s.rootMask[addr/64]&(1<<(addr%64)) != 0 {
		s.heapTouched = true
	}
	if s.flat != nil {
		s.flat[addr] = x
		return
	}
	// Small worlds only touch the first page. Keep it outside the
	// tree to avoid building a path for every scalar write.
	w := s.beginWrites()
	if addr < 16 {
		if !w.hasFirst {
			if s.blocks.at(s.first)[addr] == x {
				return
			}
			w.first = *s.blocks.at(s.first)
			w.hasFirst = true
		}
		w.first[addr] = x
		return
	}
	index := addr >> pageShift
	b := w.page(index)
	if b == nil {
		prev := s.pageAt(addr)
		if prev[addr&15] == x {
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
		w.touched = append(w.touched, index<<pageShift)
	}
	b[addr&15] = x
}

// readWords copies a contiguous heap object into the collector's workspace.
func (s *image) readWords(addr int64, dst []int64) {
	if s.flat != nil {
		copy(dst, s.flat[addr:])
		return
	}
	for len(dst) > 0 {
		n := copy(dst, s.pageAt(addr)[addr&15:])
		addr += int64(n)
		dst = dst[n:]
	}
}

// writeWords skips unchanged spans. Most pages of a large buffer stay
// in place when the collector renumbers the objects around it.
func (s *image) writeWords(addr int64, src []int64) {
	if s.flat != nil {
		copy(s.flat[addr:], src)
		return
	}
	for len(src) > 0 {
		page := s.pageAt(addr)[addr&15:]
		n := min(len(page), len(src))
		if !slices.Equal(page[:n], src[:n]) {
			for i, x := range src[:n] {
				if page[i] != x {
					s.store(addr+int64(i), x)
				}
			}
		}
		addr += int64(n)
		src = src[n:]
	}
}

// replace commits siblings together so map iteration order cannot produce
// transient versions of their parent.
func (s *image) replace(id int64, shift int, addresses []int64) int64 {
	if shift == 0 {
		return s.intern(*s.writes.page(addresses[0] >> pageShift))
	}
	parent := *s.blocks.at(id)
	for len(addresses) > 0 {
		i := addresses[0] >> shift & 15
		end := 1
		for end < len(addresses) && addresses[end]>>shift&15 == i {
			end++
		}
		parent[i] = s.replace(parent[i], shift-pageShift, addresses[:end])
		addresses = addresses[end:]
	}
	return s.intern(parent)
}

// commitPages merges dirty pages into a new root, leaving the parent's tree
// intact.
func (s *image) commitPages() {
	w := s.writes
	if w == nil {
		return
	}
	if w.hasFirst {
		s.first = s.intern(w.first)
	}
	if len(w.touched) > 0 {
		addresses := w.touched
		slices.Sort(addresses)
		// Grow only far enough to reach the highest write. Removing
		// empty levels after a clear restores the original state key.
		high := addresses[len(addresses)-1]
		if s.shift == 0 {
			s.shift = pageShift
		}
		for high>>(s.shift+pageShift) != 0 {
			s.root = s.intern(page{s.root})
			s.shift += pageShift
		}
		s.root = s.replace(s.root, int(s.shift), addresses)
		for s.shift > pageShift {
			parent := s.blocks.at(s.root)
			if !slices.Equal(parent[1:], s.blocks.at(0)[1:]) {
				break
			}
			s.root = parent[0]
			s.shift -= pageShift
		}
		if s.root == 0 {
			s.shift = 0
		}
	}
	s.discardWrites()
}

// arena stores immutable slices for one search. Each slice ends at its
// capacity so appending cannot overwrite a neighbor.
type arena[T any] []T

// save copies src into the arena and limits the result's capacity to its
// length.
func (a *arena[T]) save(src []T) []T {
	n := len(src)
	if n == 0 {
		return nil
	}
	if n > len(*a) {
		*a = make([]T, max(n, 4096/int(reflect.TypeFor[T]().Size())))
	}
	dst := (*a)[:n:n]
	*a = (*a)[n:]
	copy(dst, src)
	return dst
}

// bytesOf counts snapshot payload and excludes spare capacity, map buckets,
// compiler metadata and the traversal's visited set.
func bytesOf[T any](items []T) int64 { return int64(len(items)) * int64(reflect.TypeFor[T]().Size()) }

// record keeps a full reference snapshot for each explored prefix.
func (s *image) record() ModelState {
	s.retained += int64(reflect.TypeFor[image]().Size()) + bytesOf(s.actors) + bytesOf(s.timers) + bytesOf(s.flat) + bytesOf(s.objects)
	for _, t := range s.actors {
		s.retained += bytesOf(t.stack) + bytesOf(t.frames)
		for _, f := range t.frames {
			s.retained += bytesOf(f.regs) + bytesOf(f.defers)
		}
	}
	id := ModelState(len(s.copies))
	s.copies = append(s.copies, s)
	return id
}

// pageStore holds interned pages in fixed chunks, so growing it never
// copies the pages already stored.
type pageStore [][]page

const pageChunk = 64 // 8 KiB even for a machine with just the zero page

func (b pageStore) at(id int64) *page { return &b[id/pageChunk][id%pageChunk] }

func (b pageStore) len() int {
	if len(b) == 0 {
		return 0
	}
	return (len(b)-1)*pageChunk + len(b[len(b)-1])
}

func (b *pageStore) add(data page) {
	if n := len(*b); n == 0 || len((*b)[n-1]) == pageChunk {
		*b = append(*b, make([]page, 0, pageChunk))
	}
	last := &(*b)[len(*b)-1]
	*last = append(*last, data)
}
