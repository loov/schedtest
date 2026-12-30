package schedtest

import "reflect"

func (p *modelExecution) initPages() { p.retained += p.pages.Init() }

func (s *image) commitPages() { s.retained += s.tree.Commit(&s.pages) }

func (s *image) discardWrites() { s.tree.Discard(&s.pages) }

// load reads a word from the active flat or paged heap.
func (s *image) load(addr int64) int64 {
	if s.flat != nil {
		return s.flat[addr]
	}
	return s.tree.Load(&s.pages, addr)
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
	s.tree.Store(&s.pages, addr, x)
}

// readWords copies a contiguous heap object into the collector's workspace.
func (s *image) readWords(addr int64, dst []int64) {
	if s.flat != nil {
		copy(dst, s.flat[addr:])
		return
	}
	s.tree.Read(&s.pages, addr, dst)
}

// writeWords copies the collector's compacted heap above fixedEnd.
func (s *image) writeWords(addr int64, src []int64) {
	if s.flat != nil {
		copy(s.flat[addr:], src)
		return
	}
	if s.tree.Write(&s.pages, addr, src) {
		s.heapTouched = true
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

// record keeps a full reference snapshot for each explored prefix.
func (s *image) record() ModelState {
	s.retained += int64(reflect.TypeFor[image]().Size()) + bytesOf(s.actors) + bytesOf(s.timers) + bytesOf(s.flat) + bytesOf(s.objects)
	for _, t := range s.actors {
		s.retained += bytesOf(t.stack) + bytesOf(t.frames)
		for _, f := range t.frames {
			s.retained += bytesOf(f.regs) + bytesOf(f.defers)
		}
	}
	id := stateID(len(s.copies))
	s.copies = append(s.copies, s)
	return id
}
