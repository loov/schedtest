package schedtest

import (
	"encoding/binary"
	"reflect"
)

// frameID covers the stack, gate, variant count and wake time. Another
// actor can change the wait addresses without running this continuation.
type actorKey struct {
	frame, mutex, cond, signal, join int64
}

func (p *program) actorID(t *thread) uint32 {
	key := actorKey{t.frameID, t.mutex, t.cond, t.signal, t.join}
	if id, ok := p.actorIDs[key]; ok {
		return id
	}
	id := uint32(len(p.savedActors))
	if int(id) != len(p.savedActors) {
		panic("too many actor states")
	}
	p.actorIDs[key] = id
	p.savedActors = append(p.savedActors, *t)
	p.retained += int64(reflect.TypeFor[thread]().Size() + reflect.TypeFor[actorKey]().Size() + 4)
	return id
}

// snapshotKey encodes a sealed image. Actor count is fixed for the
// program. All other variable-length fields have explicit boundaries.
func (s *image) snapshotKey(layout int64) []byte {
	key := binary.AppendUvarint(s.scratch[:0], uint64(layout))
	key = binary.AppendUvarint(key, uint64(s.size))
	key = binary.AppendUvarint(key, uint64(s.first))
	key = binary.AppendUvarint(key, uint64(s.root)<<5|uint64(s.shift))
	key = binary.AppendUvarint(key, uint64(s.now))
	key = binary.AppendUvarint(key, uint64(s.str(s.failure))<<1|uint64(boolWord(s.violation)))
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
