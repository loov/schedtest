package schedtest

import (
	"cmp"
	"go/types"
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
func (v *Executor) mapRead(addr int64, mask uint64) int64 {
	if v.tracking == nil {
		return v.Load(addr)
	}
	prior := v.tracking.Read
	x := v.Load(addr)
	v.tracking.Read = prior | mask
	return x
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

// entries reads the interned, sorted key/value pairs behind a map handle.
// Updates replace the list so forks can share earlier versions. Range
// visits keys in this sorted order, never Go's randomized order, so a
// program that depends on iteration order is checked with one order only.
func (v *Executor) entries(addr int64) []int64 {
	if addr == 0 {
		return nil
	}
	return v.values[v.mapRead(addr, mapAll(addr))]
}

// find locates a key or its insertion point in a sorted entry list. A nil
// map has no entries, so its key type is never inspected. Maps that hold
// entries have integer, string or boolean keys, checked at load.
func (v *Executor) find(data []int64, key int64, typ types.Type) (int, bool) {
	if len(data) == 0 {
		return 0, false
	}
	kind := typ.Underlying().(*types.Basic).Info()
	compare := func(x int64) int {
		switch {
		case kind&types.IsString != 0:
			return strings.Compare(v.text[x], v.text[key])
		case kind&types.IsUnsigned != 0:
			return cmp.Compare(uint64(x), uint64(key))
		}
		return cmp.Compare(x, key)
	}
	i := sort.Search(len(data)/2, func(i int) bool { return compare(data[2*i]) >= 0 })
	return 2 * i, i < len(data)/2 && compare(data[2*i]) == 0
}

// update copies the map's entries to insert or replace a key without changing
// earlier states.
func (v *Executor) update(m, key, val ssa.Value) {
	addr := v.eval(m)
	if addr == 0 {
		if val != nil {
			panic("assignment to entry in nil map")
		}
		return
	}
	k := v.eval(key)
	mask := mapKey(addr, k)
	data := v.values[v.mapRead(addr, mask)]
	i, found := v.find(data, k, key.Type())
	if val == nil && !found {
		return
	}
	data = slices.Clone(data)
	switch {
	case val == nil:
		data = slices.Delete(data, i, i+2)
	case found:
		data[i+1] = v.eval(val)
	default:
		data = slices.Insert(data, i, k, v.eval(val))
	}
	if len(data) == 0 {
		v.mapWrite(addr, 0, mask)
	} else {
		v.mapWrite(addr, v.pack(data...), mask)
	}
}

// lookup reads a map element and packs the presence flag for a comma-ok
// lookup.
func (v *Executor) lookup(i *ssa.Lookup) int64 {
	addr, k := v.eval(i.X), v.eval(i.Index)
	var data []int64
	if addr != 0 {
		data = v.values[v.mapRead(addr, mapKey(addr, k))]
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
	for j := v.Load(it + 2); j < int64(len(original)); j += 2 {
		v.Store(it+2, j+2)
		key := original[j]
		if k, ok := v.find(data, key, i.Type().(*types.Tuple).At(1).Type()); ok {
			return v.pack(1, key, data[k+1])
		}
	}
	return v.pack(0, 0, 0)
}
