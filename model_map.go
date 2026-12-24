package schedtest

import (
	"cmp"
	"go/types"
	"maps"
	"slices"
	"sort"
	"strings"

	"golang.org/x/tools/go/ssa"
)

// mapKey selects one of eight dependency bits per map. Whole-map operations
// conflict with every bucket.
func mapKey(addr, key int64) uint64 { return 1 << ((addr*8 + (key & 7)) & 63) }

// mapAll selects every dependency bit for operations that observe the whole
// map.
func mapAll(addr int64) uint64 { return 255 << ((addr * 8) & 63) }

// mapRead loads the current entry list and records which keys the operation
// reads.
func (v *Executor) mapRead(addr int64, mask uint64) []int64 {
	var prior uint64
	if v.tracking != nil {
		prior = v.tracking.Read
	}
	x := v.Load(addr)
	if v.tracking != nil {
		v.tracking.Read = prior | mask
	}
	if data := v.mapEdits[addr]; data != nil {
		return data
	}
	return v.values[x]
}

// mapWrite replaces the entry list and records which keys the operation
// changes.
func (v *Executor) mapWrite(addr, x int64, mask uint64) {
	if v.tracking == nil {
		v.Store(addr, x)
		return
	}
	prior := v.tracking.Write
	v.Store(addr, x)
	v.tracking.Write = prior | mask
}

// entries reads the key/value pairs behind a map handle in range order.
// Updates replace the list so forks can share earlier versions.
func (v *Executor) entries(addr int64) []int64 {
	if addr == 0 {
		return nil
	}
	return v.mapRead(addr, mapAll(addr))
}

// addressKey reports whether map keys of type t are addresses, which the
// collector relocates.
func addressKey(t types.Type) bool {
	switch t.Underlying().(type) {
	case *types.Pointer, *types.Chan:
		return true
	}
	return false
}

// keyKinds lists the basic kind of each word of a map key: a pointer or
// channel, compared by address, or a boolean, integer or string, or a
// struct or array of them. It returns nil for any other key, such as an
// interface, or a struct with a pointer field, which the collector does
// not relocate.
func keyKinds(t types.Type) []types.BasicInfo {
	if addressKey(t) {
		return []types.BasicInfo{types.IsInteger}
	}
	return scalarKinds(t)
}

// scalarKinds is keyKinds for keys without addresses.
func scalarKinds(t types.Type) []types.BasicInfo {
	// Even a struct with only integer fields can hold a movable model
	// address, as a copied trace.Task does.
	if kind, ok := specialKind(t); ok {
		if kind != traceScalar {
			return nil
		}
		// width stores a special scalar in one word, regardless of
		// how many fields the Go implementation uses.
		return []types.BasicInfo{types.IsInteger}
	}
	switch u := t.Underlying().(type) {
	case *types.Basic:
		if u.Info()&(types.IsBoolean|types.IsInteger|types.IsString) == 0 {
			return nil
		}
		return []types.BasicInfo{u.Info()}
	case *types.Struct:
		var kinds []types.BasicInfo
		for field := range u.Fields() {
			k := scalarKinds(field.Type())
			if k == nil || len(k) > maxWords-len(kinds) {
				return nil
			}
			kinds = append(kinds, k...)
		}
		if len(kinds) == 0 {
			// An empty struct still takes one word, as in width.
			return []types.BasicInfo{types.IsInteger}
		}
		return kinds
	case *types.Array:
		elem := scalarKinds(u.Elem())
		if elem == nil || u.Len() > maxWords/int64(len(elem)) {
			return nil
		}
		if u.Len() == 0 {
			return []types.BasicInfo{types.IsInteger}
		}
		kinds := make([]types.BasicInfo, 0, int(u.Len())*len(elem))
		for range u.Len() {
			kinds = append(kinds, elem...)
		}
		return kinds
	}
	return nil
}

// compareKey orders two map keys word by word. A multiword key is a packed
// aggregate, where zero stands for all zero words.
func (v *Executor) compareKey(kinds []types.BasicInfo, x, y int64) int {
	if len(kinds) == 1 {
		return v.compareWord(kinds[0], x, y)
	}
	if x == y {
		return 0
	}
	var xs, ys []int64
	if x != 0 {
		xs = v.values[x]
	}
	if y != 0 {
		ys = v.values[y]
	}
	for i, kind := range kinds {
		var a, b int64
		if xs != nil {
			a = xs[i]
		}
		if ys != nil {
			b = ys[i]
		}
		if c := v.compareWord(kind, a, b); c != 0 {
			return c
		}
	}
	return 0
}

// compareWord orders a boolean, integer or string word.
func (v *Executor) compareWord(kind types.BasicInfo, x, y int64) int {
	switch {
	case kind&types.IsString != 0:
		return strings.Compare(v.text[x], v.text[y])
	case kind&types.IsUnsigned != 0:
		return cmp.Compare(uint64(x), uint64(y))
	}
	return cmp.Compare(x, y)
}

// find locates a key or its insertion point in a map entry list. A nil
// map has no entries. Analysis checks keyKinds for allocated maps.
func (v *Executor) find(data []int64, key int64, typ types.Type) (int, bool) {
	if len(data) == 0 {
		return 0, false
	}
	// Collection and symmetry can reorder addresses. Keep these maps in
	// insertion order so every runner sees the same first key.
	if addressKey(typ) {
		for i := 0; i < len(data); i += 2 {
			if data[i] == key {
				return i, true
			}
		}
		return len(data), false
	}
	kinds := v.keyLayouts[typ]
	if kinds == nil {
		if v.keyLayouts == nil {
			v.keyLayouts = map[types.Type][]types.BasicInfo{}
		}
		kinds = keyKinds(typ)
		v.keyLayouts[typ] = kinds
	}
	compare := func(x int64) int { return v.compareKey(kinds, x, key) }
	i := sort.Search(len(data)/2, func(i int) bool { return compare(data[2*i]) >= 0 })
	return 2 * i, i < len(data)/2 && compare(data[2*i]) == 0
}

// checkNilKey checks the dynamic types in a key even when there are no
// entries to search. Assignment to a nil map has its own panic instead.
func (v *Executor) checkNilKey(t types.Type, key int64) {
	if needsGoEquality(t) {
		words := v.words(key, width(t))
		v.equalParts(t, words, words, "hash of unhashable type: ")
	}
}

// update copies the map's entries to insert or replace a key without changing
// earlier states.
func (v *Executor) update(m, key, val ssa.Value) {
	addr := v.eval(m)
	if addr == 0 {
		if val != nil {
			panic(runtimeError("assignment to entry in nil map"))
		}
		v.checkNilKey(key.Type(), v.eval(key))
		return
	}
	k := v.eval(key)
	mask := mapKey(addr, k)
	data := v.mapRead(addr, mask)
	i, found := v.find(data, k, key.Type())
	if val == nil && !found {
		return
	}
	if !found && addressKey(key.Type()) {
		// Inserting distinct address keys in a different order affects range.
		mask = mapAll(addr)
	}
	// Small edits fit on the stack. For larger maps, interning after
	// each insertion would retain every prefix of the map forever.
	var buf [16]int64
	if len(data) < len(buf) && v.mapEdits[addr] == nil {
		small := v.editEntries(append(buf[:0], data...), i, found, k, val)
		var id int64
		if len(small) > 0 {
			id = v.pack(small...)
		}
		v.mapWrite(addr, id, mask)
		return
	}
	// Check and record every write now, even while the entry list is
	// private to this step. Aliases see the same edits through mapRead.
	v.mapWrite(addr, 0, mask)
	if v.mapEdits == nil {
		v.mapEdits = make(map[int64][]int64)
	}
	if v.mapEdits[addr] == nil {
		capacity := len(data)
		if !found {
			capacity += 2
		}
		data = append(make([]int64, 0, capacity), data...)
	}
	v.mapEdits[addr] = v.editEntries(data, i, found, k, val)
}

// Keep this out of update's closure so escape analysis can distinguish
// the two callers. Only the edits saved in mapEdits outlive update.
func (v *Executor) editEntries(data []int64, i int, found bool, k int64, val ssa.Value) []int64 {
	switch {
	case val == nil:
		return slices.Delete(data, i, i+2)
	case found:
		data[i+1] = v.eval(val)
		return data
	default:
		return slices.Insert(data, i, k, v.eval(val))
	}
}

// publishMaps interns only the final contents, in a stable order. mapWrite
// already recorded the accesses and stored zero for any empty maps.
func (v *Executor) publishMaps() {
	for _, addr := range slices.Sorted(maps.Keys(v.mapEdits)) {
		if data := v.mapEdits[addr]; len(data) != 0 {
			v.store(addr, v.pack(data...))
		}
	}
	v.mapEdits = nil
}

// lookup reads a map element and packs the presence flag for a comma-ok
// lookup.
func (v *Executor) lookup(i *ssa.Lookup) int64 {
	addr, k := v.eval(i.X), v.eval(i.Index)
	var data []int64
	if addr != 0 {
		data = v.mapRead(addr, mapKey(addr, k))
	} else {
		v.checkNilKey(i.Index.Type(), k)
	}
	j, ok := v.find(data, k, i.Index.Type())
	var x int64
	if ok {
		x = data[j+1]
	}
	if i.CommaOk {
		return v.pack(x, boolWord(ok))
	}
	return x
}

// next walks the keys saved at range entry. It skips deleted keys, reads
// current values and omits new keys.
func (v *Executor) next(i *ssa.Next) int64 {
	it := v.eval(i.Iter)
	data := v.entries(v.Load(it))
	original := v.values[v.Load(it+1)]
	for j := v.Load(it + 2); j < int64(len(original)); j++ {
		v.Store(it+2, j+1)
		key := original[j]
		if k, ok := v.find(data, key, i.Iter.(*ssa.Range).X.Type().Underlying().(*types.Map).Key()); ok {
			return v.pack(1, key, data[k+1])
		}
	}
	return v.pack(0, 0, 0)
}
