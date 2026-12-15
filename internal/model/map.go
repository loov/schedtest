package model

import (
	"cmp"
	"go/types"
	"slices"
	"strings"

	"golang.org/x/tools/go/ssa"
)

// The map handle points to an interned, sorted list of key/value pairs.
// An update replaces the list, so forks can share every earlier version.
func (v *vm) entries(addr word) []word {
	if addr == 0 {
		return nil
	}
	return v.values[v.get(addr)]
}

func (v *vm) find(data []word, key word, typ types.Type) (int, bool) {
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
	data := v.entries(addr)
	k := v.eval(key)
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
		v.put(addr, 0)
	} else {
		v.put(addr, v.pack(data...))
	}
}

func (v *vm) lookup(i *ssa.Lookup) word {
	data := v.entries(v.eval(i.X))
	j, ok := v.find(data, v.eval(i.Index), i.Index.Type())
	var x word
	if ok {
		x = data[j+1]
	}
	if i.CommaOk {
		return v.pack(x, flag(ok))
	}
	return x
}

// Snapshot the keys at range entry. A deleted key is skipped and an
// overwritten key returns its current value. New keys are omitted.
func (v *vm) next(i *ssa.Next) word {
	it := v.eval(i.Iter)
	data := v.entries(v.get(it))
	original := v.values[v.get(it+1)]
	for j := v.get(it + 2); j < word(len(original)); j += 2 {
		v.put(it+2, j+2)
		key := original[j]
		if k, ok := v.find(data, key, i.Type().(*types.Tuple).At(1).Type()); ok {
			return v.pack(1, key, data[k+1])
		}
	}
	return v.pack(0, 0, 0)
}
