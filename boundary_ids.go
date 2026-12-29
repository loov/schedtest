//go:build schedtest_ssa

package schedtest

import (
	"hash/maphash"
	"reflect"
	"sync"
)

// Go stores map keys larger than 128 bytes indirectly. A second copy
// of every such snapshot costs one allocation per visited state.
func snapshotIDs[S comparable](initial S, mode ModelMode) (func(ModelState) S, func(S) ModelState, func() int64) {
	size := int64(reflect.TypeFor[S]().Size())
	if mode == ModelOptimized && size > 128 {
		table := &wideSnapshots[S]{
			initial:  initial,
			index:    map[uint64]ModelState{maphash.Comparable(seed, initial): 0},
			pageSize: int(max(1, min(64, 16384/size))),
		}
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
			panic(limitation("compiled state ID limit exceeded"))
		}
		if ids != nil {
			ids[s] = id
		}
		states = append(states, s)
		return id
	}
	return load, save, storage
}

// The initial state stands alone so constructing a machine for a typed
// search does not reserve a page. Later IDs address fixed-size pages
// directly. Growing the index never copies the stored snapshots.
type wideSnapshots[S comparable] struct {
	mu       sync.Mutex
	initial  S
	pages    [][]S
	pageSize int
	index    map[uint64]ModelState
}

func (t *wideSnapshots[S]) storage() int64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	// Each index entry has a hash and an ID. As for small snapshots,
	// exclude spare capacity and map overhead.
	return int64(len(t.index)) * (int64(reflect.TypeFor[S]().Size()) + 8 + 4)
}

func (t *wideSnapshots[S]) at(id ModelState) *S {
	if id == 0 {
		return &t.initial
	}
	i := int(id - 1)
	return &t.pages[i/t.pageSize][i%t.pageSize]
}

func (t *wideSnapshots[S]) load(id ModelState) S {
	t.mu.Lock()
	defer t.mu.Unlock()
	return *t.at(id)
}

func (t *wideSnapshots[S]) save(s S) ModelState {
	hash := maphash.Comparable(seed, s)
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.intern(hash, s)
}

// Only full equality can merge states. Entries never leave the index,
// so the first unused hash ends a collision chain.
func (t *wideSnapshots[S]) intern(hash uint64, s S) ModelState {
	for ; ; hash++ {
		id, ok := t.index[hash]
		if !ok {
			break
		}
		if *t.at(id) == s {
			return id
		}
	}
	n := len(t.index)
	id := ModelState(n)
	if int(id) != n {
		panic(limitation("compiled state ID limit exceeded"))
	}
	if (n-1)%t.pageSize == 0 {
		t.pages = append(t.pages, make([]S, 0, t.pageSize))
	}
	i := len(t.pages) - 1
	t.pages[i] = append(t.pages[i], s)
	t.index[hash] = id
	return id
}
