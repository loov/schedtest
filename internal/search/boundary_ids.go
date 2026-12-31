package search

import (
	"hash/maphash"
	"reflect"
	"sync"

	"github.com/loov/schedtest/internal/modelruntime"
	"github.com/loov/schedtest/internal/search/visited"
)

// Go stores map keys larger than 128 bytes indirectly. A second copy
// of every such snapshot costs one allocation per visited state.
func snapshotIDs[S comparable](initial S, mode ModelMode) (func(ModelState) S, func(S) ModelState, func() int64) {
	size := int64(reflect.TypeFor[S]().Size())
	if mode == ModelOptimized && size > visited.MaxInlineKey {
		table := &wideSnapshots[S]{pages: visited.NewPages[S]()}
		table.save(initial)
		return table.load, table.save, table.storage
	}
	var mu sync.Mutex
	states := []S{initial}
	var ids map[S]ModelState
	perState := size
	if mode == ModelOptimized {
		ids = map[S]ModelState{initial: 0}
		// Also count the map key and ID, excluding map overhead and spare capacity.
		perState = 2*perState + int64(reflect.TypeFor[ModelState]().Size())
	}
	storage := func() int64 {
		mu.Lock()
		defer mu.Unlock()
		return int64(len(states)) * perState
	}
	load := func(id ModelState) S {
		mu.Lock()
		defer mu.Unlock()
		return states[id]
	}
	save := func(s S) ModelState {
		mu.Lock()
		defer mu.Unlock()
		if id, ok := ids[s]; ok {
			return id
		}
		id := ModelState(len(states))
		if int(id) != len(states) {
			panic(modelruntime.Limitation("compiled state ID limit exceeded"))
		}
		if ids != nil {
			ids[s] = id
		}
		states = append(states, s)
		return id
	}
	return load, save, storage
}

type wideSnapshots[S comparable] struct {
	mu    sync.Mutex
	pages *visited.Pages[S]
}

func (t *wideSnapshots[S]) storage() int64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	// Count one copy of each key and its occupied index slot.
	return int64(t.pages.Count()) * (int64(reflect.TypeFor[S]().Size()) + int64(reflect.TypeFor[visited.Slot[ModelState]]().Size()))
}

func (t *wideSnapshots[S]) load(id ModelState) S {
	t.mu.Lock()
	defer t.mu.Unlock()
	return *t.pages.At(uint32(id))
}

func (t *wideSnapshots[S]) save(s S) ModelState {
	h := maphash.Comparable(Seed, s)
	t.mu.Lock()
	defer t.mu.Unlock()
	id, _, ok := t.pages.Claim(uint32(h), s)
	if !ok {
		panic(modelruntime.Limitation("compiled state ID limit exceeded"))
	}
	return ModelState(id)
}
