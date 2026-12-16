package schedtest

import (
	"reflect"
	"slices"
)

// page holds 16 words in a sparse radix tree. A transition owns its dirty
// pages and shares unchanged subtrees with its parent.
type page [16]int64

const pageShift = 4

// intern assigns equal pages the same ID so their parents can share them.
func (p *program) intern(data page) int64 {
	if id, ok := p.pages[data]; ok {
		return id
	}
	id := int64(len(p.blocks))
	p.retained += 2 * int64(reflect.TypeFor[page]().Size())
	p.pages[data] = id
	p.blocks = append(p.blocks, data)
	return id
}

// pageAt resolves a word address to its page, preferring uncommitted changes.
func (s *image) pageAt(addr int64) *page {
	if addr < 16 {
		if s.pending != nil {
			return s.pending
		}
		return &s.blocks[s.first]
	}
	if b := s.dirty[addr>>pageShift]; b != nil {
		return b
	}
	// Pages above the current root read as zero.
	if addr>>(s.shift+pageShift) != 0 {
		return &s.blocks[0]
	}
	id := s.root
	for shift := s.shift; shift > 0 && id != 0; shift -= pageShift {
		id = s.blocks[id][addr>>shift&15]
	}
	return &s.blocks[id]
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
	if s.flat != nil {
		s.flat[addr] = x
		return
	}
	// Small worlds only touch the first page. Keep it outside the
	// tree to avoid building a path for every scalar write.
	if addr < 16 {
		if s.pending == nil {
			if s.blocks[s.first][addr] == x {
				return
			}
			s.pending = new(page)
			*s.pending = s.blocks[s.first]
		}
		s.pending[addr] = x
		return
	}
	index := addr >> pageShift
	b := s.dirty[index]
	if b == nil {
		prev := s.pageAt(addr)
		if prev[addr&15] == x {
			return
		}
		if s.dirty == nil {
			s.dirty = make(map[int64]*page)
		}
		b = new(page)
		*b = *prev
		s.dirty[index] = b
	}
	b[addr&15] = x
}

// replace commits siblings together so map iteration order cannot produce
// transient versions of their parent.
func (s *image) replace(id int64, shift int, addresses []int64) int64 {
	if shift == 0 {
		return s.intern(*s.dirty[addresses[0]>>pageShift])
	}
	parent := s.blocks[id]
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
	if s.pending != nil {
		s.first = s.intern(*s.pending)
		s.pending = nil
	}
	if len(s.dirty) > 0 {
		var local [8]int64
		addresses := local[:0]
		for index := range s.dirty {
			addresses = append(addresses, index<<pageShift)
		}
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
			parent := &s.blocks[s.root]
			if !slices.Equal(parent[1:], s.blocks[0][1:]) {
				break
			}
			s.root = parent[0]
			s.shift -= pageShift
		}
		if s.root == 0 {
			s.shift = 0
		}
		s.dirty = nil
	}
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

// record retains the image under a fresh state ID and counts its snapshot
// storage.
func (s *image) record() ModelState {
	s.retained += int64(reflect.TypeFor[image]().Size()) + bytesOf(s.actors) + bytesOf(s.timers) + bytesOf(s.flat)
	if s.flat != nil || len(s.images) == 0 {
		s.retained += bytesOf(s.objects)
	}
	if s.flat != nil {
		for _, t := range s.actors {
			s.retained += bytesOf(t.stack) + bytesOf(t.frames)
			for _, f := range t.frames {
				s.retained += bytesOf(f.regs) + bytesOf(f.defers)
			}
		}
	}
	id := ModelState(len(s.images))
	s.images = append(s.images, s)
	return id
}
