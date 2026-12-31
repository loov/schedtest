package schedtest

import (
	"encoding/binary"
	"hash/maphash"
	"reflect"

	"github.com/loov/schedtest/internal/modelruntime"
	"github.com/loov/schedtest/internal/modelruntime/memory"
	"github.com/loov/schedtest/internal/search"
	"github.com/loov/schedtest/internal/search/visited"
)

// actorKey identifies an actor's state. Every cache, order and symmetry key
// that tells actors apart starts from thread.key, so a new part of an actor
// belongs here or in the saved frame.
//
// frame is the frameID, which covers the stack, gate, variant count, wake
// time and started flag. Another actor can change the rest without running
// this continuation.
type actorKey struct {
	frame, mutex, cond, signal, join, held int64
}

// key returns the identity of a saved actor.
func (t *thread) key() actorKey {
	return actorKey{t.frameID, t.mutex, t.cond, t.signal, t.join, t.held}
}

// words lists every field of the key in the order symmetry sorts actors.
func (k actorKey) words() [6]int64 {
	return [6]int64{k.frame, k.mutex, k.cond, k.signal, k.join, k.held}
}

func (p *modelExecution) actorID(t *thread) uint32 {
	// Frame ID zero stands for an actor with no frames.
	if t.frameID == 0 && len(t.frames) > 0 {
		panic(modelruntime.Limitation("internal error: snapshot of an unsaved thread"))
	}
	key := t.key()
	if t.savedID != 0 && key == t.savedKey {
		return t.savedID - 1
	}
	id, ok := p.actorIDs[key]
	if !ok {
		id = uint32(len(p.savedActors))
		if int(id) != len(p.savedActors) {
			panic(modelruntime.Limitation("too many actor states"))
		}
		p.actorIDs[key] = id
	}
	t.savedKey, t.savedID = key, id+1
	if len(t.frames) != 0 {
		f := t.top()
		f.keep[f.pc].lastActor = t.savedID
	}
	if !ok {
		p.savedActors = append(p.savedActors, *t)
		p.retained += int64(reflect.TypeFor[thread]().Size() + reflect.TypeFor[actorKey]().Size() + 4)
	}
	return id
}

// freeze returns a state ID, reusing an existing snapshot when the runner
// merges states. The flat reference runner never merges: it gives every
// prefix its own ID so a comparison sees each path in full.
func (s *image) freeze() ModelState {
	if s.flat != nil {
		if s.peer != nil {
			s.mismatch = s.difference(s.peer)
			if s.limited && !s.peer.limited && s.peer.failure != "" {
				// The failure is real, so do not hide it behind the limit.
				s.failure += "; the optimized runner failed with: " + s.peer.failure
			}
		}
		return s.record()
	}
	k := s.snapshotKey(s.seal())
	id, added := s.states.intern(k, uint32(maphash.Bytes(search.Seed, k)))
	if added {
		s.closedStates = append(s.closedStates, s.closed)
		indexBytes := reflect.TypeFor[visited.Slot[ModelState]]().Size() + reflect.TypeFor[int]().Size()
		s.retained += int64(len(k)) + int64(indexBytes)
	}
	return id
}

// snapshotKey encodes a sealed image. Actor count is fixed for the
// program. All other variable-length fields have explicit boundaries.
func (s *image) snapshotKey(layout int64) []byte {
	key := binary.AppendUvarint(s.scratch[:0], uint64(layout))
	key = binary.AppendUvarint(key, uint64(s.size))
	first, root := s.tree.Key()
	key = binary.AppendUvarint(key, uint64(first))
	key = binary.AppendUvarint(key, uint64(root))
	key = binary.AppendUvarint(key, uint64(s.now))
	key = binary.AppendUvarint(key, uint64(s.internText(s.failure, true))<<3|uint64(boolWord(s.misused))<<2|uint64(boolWord(s.limited))<<1|uint64(boolWord(s.violation)))
	if s.failure != "" {
		key = binary.AppendUvarint(key, uint64(s.internText(s.panicType, true)))
	}
	for i := range s.actors {
		key = binary.AppendUvarint(key, uint64(s.actorID(&s.actors[i])))
	}
	key = binary.AppendUvarint(key, uint64(len(s.timers)))
	for _, tm := range s.timers {
		key = binary.AppendUvarint(key, uint64(tm.callback))
		key = binary.AppendUvarint(key, uint64(tm.due))
		key = binary.AppendUvarint(key, uint64(tm.handle))
		key = binary.AppendUvarint(key, uint64(tm.period))
		key = binary.AppendUvarint(key, uint64(tm.ctx))
	}
	// The indexed symmetry walk can keep its heap flat.
	for _, word := range s.flat {
		key = binary.LittleEndian.AppendUint64(key, uint64(word))
	}
	s.scratch = key
	return key
}

// snapshotView holds a decoded state for repeated offers and steps.
type snapshotView struct {
	id    ModelState
	valid bool
	image
}

// view borrows a snapshot under the program lock. Keep the two most
// recent views so diagnostics can compare a pair of states. Only keys,
// interned actors and heap pages survive eviction from these buffers.
func (p *modelExecution) view(id ModelState) *image {
	if p.reference {
		return p.copies[id]
	}
	v := &p.views[p.recent]
	if !v.valid || v.id != id {
		p.recent ^= 1
		v = &p.views[p.recent]
		if !v.valid || v.id != id {
			v.decode(p, p.states.key(id))
			v.closed = p.closedStates[id]
			v.id, v.valid = id, true
		}
	}
	return &v.image
}

// decode reverses snapshotKey for paged snapshots. A flat symmetry walk
// only needs equality and never enters the state ID table.
func (s *image) decode(p *modelExecution, data []byte) {
	read := func() int64 {
		n, size := binary.Uvarint(data)
		if size <= 0 {
			panic(modelruntime.Limitation("internal error: invalid snapshot key"))
		}
		data = data[size:]
		return int64(n)
	}
	*s = image{modelExecution: p, actors: s.actors, timers: s.timers[:0]}
	s.lastLayout = read()
	s.objects = p.objectLayouts[s.lastLayout]
	s.size = read()
	s.tree = memory.Restore(read(), read())
	s.now = read()
	failure := read()
	s.failure, s.violation, s.limited, s.misused = p.text[failure>>3], failure&1 != 0, failure&2 != 0, failure&4 != 0
	if s.failure != "" {
		s.panicType = p.text[read()]
	}
	if s.actors == nil {
		s.actors = make([]thread, p.actorCount)
	}
	for i := range s.actors {
		s.actors[i] = p.savedActors[read()]
	}
	for range read() {
		s.timers = append(s.timers, timer{callback: read(), due: read(), handle: read(), period: read(), ctx: read()})
	}
	if len(data) != 0 {
		panic(modelruntime.Limitation("internal error: invalid snapshot key"))
	}
}
