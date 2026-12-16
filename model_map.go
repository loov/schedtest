package schedtest

import (
	"cmp"
	"go/types"
	"slices"
	"strings"

	"golang.org/x/tools/go/ssa"
)

// Eight dependency bits per map distinguish individual keys. Operations
// that observe the entire map conflict with every bucket.
func mapKey(addr, key int64) uint64 { return 1 << ((addr*8 + (key & 7)) & 63) }
func mapAll(addr int64) uint64      { return 255 << ((addr * 8) & 63) }

func (v *vm) mapRead(addr int64, mask uint64) int64 {
	if v.tracking == nil {
		return v.get(addr)
	}
	prior := v.tracking.Read
	x := v.get(addr)
	v.tracking.Read = prior | mask
	return x
}

func (v *vm) mapWrite(addr, x int64, mask uint64) {
	if v.tracking == nil {
		v.put(addr, x)
		return
	}
	prior := v.tracking.Write
	v.put(addr, x)
	v.tracking.Write = prior | mask
}

// The map handle points to an interned, sorted list of key/value pairs.
// An update replaces the list, so forks can share every earlier version.
func (v *vm) entries(addr int64) []int64 {
	if addr == 0 {
		return nil
	}
	return v.values[v.mapRead(addr, mapAll(addr))]
}

func (v *vm) find(data []int64, key int64, typ types.Type) (int, bool) {
	kind := typ.Underlying().(*types.Basic).Info()
	for i := 0; i < len(data); i += 2 {
		x := data[i]
		order := cmp.Compare(x, key)
		if kind&types.IsString != 0 {
			order = strings.Compare(v.text[x], v.text[key])
		}
		if kind&types.IsUnsigned != 0 {
			order = cmp.Compare(uint64(x), uint64(key))
		}
		if order >= 0 {
			return i, order == 0
		}
	}
	return len(data), false
}

func (v *vm) update(m, key, val ssa.Value) {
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

func (v *vm) lookup(i *ssa.Lookup) int64 {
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

// Snapshot the keys at range entry. A deleted key is skipped and an
// overwritten key returns its current value. New keys are omitted.
func (v *vm) next(i *ssa.Next) int64 {
	it := v.eval(i.Iter)
	data := v.entries(v.get(it))
	original := v.values[v.get(it+1)]
	for j := v.get(it + 2); j < int64(len(original)); j += 2 {
		v.put(it+2, j+2)
		key := original[j]
		if k, ok := v.find(data, key, i.Type().(*types.Tuple).At(1).Type()); ok {
			return v.pack(1, key, data[k+1])
		}
	}
	return v.pack(0, 0, 0)
}
