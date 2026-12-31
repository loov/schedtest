package schedtest

import (
	"cmp"
	"go/token"
	"go/types"
	"maps"
	"slices"
	"sort"
	"strings"

	"golang.org/x/tools/go/ssa"

	"github.com/loov/schedtest/internal/gosource"
	"github.com/loov/schedtest/internal/modelruntime"
)

// mapKey selects one of eight dependency bits per map. Whole-map operations
// conflict with every bucket.
func mapKey(addr, key int64) uint64 { return 1 << ((addr*8 + (key & 7)) & 63) }

// mapAll selects every dependency bit for operations that observe the whole
// map.
func mapAll(addr int64) uint64 { return 255 << ((addr * 8) & 63) }

// mapRead loads the current entry list and records which keys the operation
// reads.
func (v *executor) mapRead(addr int64, mask uint64) []int64 {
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
func (v *executor) mapWrite(addr, x int64, mask uint64) {
	v.nan = nanCursor{} // a deletion can shift entries in place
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
func (v *executor) entries(addr int64) []int64 {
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

// These keys need Go equality and can be non-reflexive. Neither raw
// register words nor a sorted search can distinguish their entries.
func dynamicKey(t types.Type) bool { return types.IsInterface(t) || floating(t) }

func (v *executor) sameKey(t types.Type, x, y int64) bool {
	if types.IsInterface(t) {
		return v.equalWords(v.lockerBox(t, x), v.lockerBox(t, y))
	}
	return v.numberBinary(t.Underlying().(*types.Basic).Kind(), token.EQL, x, y) != 0
}

func validMapKey(t types.Type) bool {
	return addressKey(t) || dynamicKey(t) || scalarKinds(t) != nil
}

type keyKind uint8

const (
	keyInt keyKind = iota
	keyUnsigned
	keyString
	keyTime
	keyIdentity // equality is stable but the word has no stable order
)

// scalarKinds describes each word of a key with no movable addresses.
func scalarKinds(t types.Type) []keyKind {
	// Even a struct with only integer fields can hold a movable model
	// address, as a copied trace.Task does.
	if kind, ok := specialKind(t); ok {
		if kind != traceScalar {
			return nil
		}
		// Some one-word values are IDs assigned on first use.
		switch {
		case isSpecial(t, "time", "Time"):
			return []keyKind{keyTime}
		case isSpecial(t, "runtime", "TypeAssertionError"):
			return []keyKind{keyIdentity}
		}
		return []keyKind{keyInt}
	}
	switch u := t.Underlying().(type) {
	case *types.Basic:
		switch {
		case u.Info()&types.IsString != 0:
			return []keyKind{keyString}
		case u.Info()&types.IsUnsigned != 0:
			return []keyKind{keyUnsigned}
		case u.Info()&(types.IsBoolean|types.IsInteger) != 0:
			return []keyKind{keyInt}
		}
	case *types.Struct:
		var kinds []keyKind
		for field := range u.Fields() {
			k := scalarKinds(field.Type())
			if k == nil || len(k) > maxWords-len(kinds) {
				return nil
			}
			kinds = append(kinds, k...)
		}
		if len(kinds) == 0 {
			// An empty struct still takes one word, as in width.
			return []keyKind{keyInt}
		}
		return kinds
	case *types.Array:
		elem := scalarKinds(u.Elem())
		if elem == nil || u.Len() > maxWords/int64(len(elem)) {
			return nil
		}
		if u.Len() == 0 {
			return []keyKind{keyInt}
		}
		kinds := make([]keyKind, 0, int(u.Len())*len(elem))
		for range u.Len() {
			kinds = append(kinds, elem...)
		}
		return kinds
	}
	return nil
}

// keyLayout returns nil for keys that keep insertion order. An
// unordered field makes the whole key unordered, including arrays.
func (p *modelExecution) keyLayout(t types.Type) []keyKind {
	if kinds, ok := p.keyLayouts[t]; ok {
		return kinds
	}
	if p.keyLayouts == nil {
		p.keyLayouts = map[types.Type][]keyKind{}
	}
	kinds := scalarKinds(t)
	if slices.Contains(kinds, keyIdentity) {
		kinds = nil
	}
	p.keyLayouts[t] = kinds
	return kinds
}

// compareKey orders two map keys word by word. A multiword key is a packed
// aggregate, where zero stands for all zero words.
func (v *executor) compareKey(kinds []keyKind, x, y int64) int {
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

// compareWord orders a scalar word by its value.
func (v *executor) compareWord(kind keyKind, x, y int64) int {
	switch kind {
	case keyTime:
		return cmp.Compare(v.subTime(x, y), 0)
	case keyString:
		return strings.Compare(v.text[x], v.text[y])
	case keyUnsigned:
		return cmp.Compare(uint64(x), uint64(y))
	}
	return cmp.Compare(x, y)
}

// find locates a key or its insertion point in a map entry list. A nil
// map has no entries. Analysis checks the key layout of allocated maps.
func (v *executor) find(data []int64, key int64, typ types.Type) (int, bool) {
	if len(data) == 0 {
		return 0, false
	}
	if dynamicKey(typ) {
		for i := 0; i < len(data); i += 2 {
			if v.sameKey(typ, data[i], key) {
				return i, true
			}
		}
		return len(data), false
	}
	kinds := v.keyLayout(typ)
	if kinds == nil {
		for i := 0; i < len(data); i += 2 {
			if data[i] == key {
				return i, true
			}
		}
		return len(data), false
	}
	compare := func(x int64) int { return v.compareKey(kinds, x, key) }
	i := sort.Search(len(data)/2, func(i int) bool { return compare(data[2*i]) >= 0 })
	return 2 * i, i < len(data)/2 && compare(data[2*i]) == 0
}

// checkNilKey checks the dynamic types in a key even when there are no
// entries to search. Assignment to a nil map has its own panic instead.
func (v *executor) checkNilKey(t types.Type, key int64) {
	if needsGoEquality(t) {
		words := v.words(key, width(t))
		v.equalParts(t, words, words, emptyMapKey)
	}
}

// update copies the map's entries to insert or replace a key without changing
// earlier states.
func (v *executor) update(m, key, val ssa.Value) {
	addr := v.eval(m)
	if addr == 0 {
		if val != nil {
			panic(plainPanic("assignment to entry in nil map"))
		}
		v.checkNilKey(key.Type(), v.eval(key))
		return
	}
	k := v.eval(key)
	mask := mapKey(addr, k)
	dynamic := dynamicKey(key.Type())
	if dynamic {
		mask = mapAll(addr)
	}
	data := v.mapRead(addr, mask)
	if dynamic {
		if val == nil && len(data) == 0 {
			v.checkNilKey(key.Type(), k)
		} else if types.IsInterface(key.Type()) {
			v.hash(k)
		}
		// A fresh marker after clear distinguishes new NaN entries from
		// those saved by a live iterator. Only NaN insertions need one.
		if val != nil && !v.sameKey(key.Type(), k, k) && v.Load(addr+1) == 0 {
			v.Store(addr+1, v.allocate(1, types.Typ[types.Int]))
		}
	}
	i, found := v.find(data, k, key.Type())
	if val == nil && !found {
		return
	}
	if !found && !dynamic && v.keyLayout(key.Type()) == nil {
		// Inserting distinct unordered keys in a different order affects range.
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
func (v *executor) editEntries(data []int64, i int, found bool, k int64, val ssa.Value) []int64 {
	switch {
	case val == nil:
		return slices.Delete(data, i, i+2)
	case found:
		data[i], data[i+1] = k, v.eval(val)
		return data
	default:
		return slices.Insert(data, i, k, v.eval(val))
	}
}

// publishMaps interns only the final contents, in a stable order. mapWrite
// already recorded the accesses and stored zero for any empty maps.
func (v *executor) publishMaps() {
	for _, addr := range slices.Sorted(maps.Keys(v.mapEdits)) {
		if data := v.mapEdits[addr]; len(data) != 0 {
			v.store(addr, v.pack(data...))
		}
	}
	v.mapEdits = nil
}

// compoundMapUpdate recognizes m[k] op= x. SSA gives the lookup and store
// the same bracket position only for a compound assignment. Instrumented
// builds split it into a read and a write, as do division and remainder.
func compoundMapUpdate(read *ssa.Lookup, op *ssa.BinOp) bool {
	if op.X != read || op.Op == token.QUO || op.Op == token.REM {
		return false
	}
	for _, ref := range *op.Referrers() {
		if store, ok := ref.(*ssa.MapUpdate); ok && store.Value == op && store.Pos() == read.Pos() {
			return !gosource.Instrumented()
		}
	}
	return false
}

// checkLookupKey accounts for operations that Go lowers to a single
// mapassign. A compound assignment hashes even on an empty map. An
// append can still panic evaluating its arguments, so leave the key
// check to the store in that case.
func (v *executor) checkLookupKey(read *ssa.Lookup, addr, key int64, empty bool) {
	t := read.Index.Type()
	if types.IsInterface(t) {
		for _, ref := range *read.Referrers() {
			switch use := ref.(type) {
			case *ssa.Call:
				if use.Pos() == read.Pos() { // marked by prepareMapAppends
					return
				}
			case *ssa.BinOp:
				if empty && compoundMapUpdate(read, use) {
					if addr == 0 {
						panic(plainPanic("assignment to entry in nil map"))
					}
					v.hash(key)
					return
				}
			}
		}
		if !empty {
			v.hash(key)
			return
		}
	}
	if empty {
		v.checkNilKey(t, key)
	}
}

// lookup reads a map element and packs the presence flag for a comma-ok
// lookup.
func (v *executor) lookup(i *ssa.Lookup) int64 {
	addr, k := v.eval(i.X), v.eval(i.Index)
	var data []int64
	if addr != 0 {
		mask := mapKey(addr, k)
		if dynamicKey(i.Index.Type()) {
			mask = mapAll(addr)
		}
		data = v.mapRead(addr, mask)
	}
	v.checkLookupKey(i, addr, k, len(data) == 0)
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
func (v *executor) next(i *ssa.Next) int64 {
	it := v.eval(i.Iter)
	addr := v.Load(it)
	data := v.entries(addr)
	typ := i.Iter.(*ssa.Range).X.Type().Underlying().(*types.Map).Key()
	original := v.values[v.Load(it+1)]
	for j := v.Load(it + 2); j < int64(len(original)); j++ {
		v.Store(it+2, j+1)
		key := original[j]
		if dynamicKey(typ) && !v.sameKey(typ, key, key) {
			// NaN entries cannot be updated or deleted individually. Their
			// relative order survives all edits except clear.
			if v.Load(it+3) != v.Load(addr+1) {
				continue
			}
			n := v.Load(it + 4)
			value := v.nextNaN(it, n, typ, data)
			v.Store(it+4, n+1)
			return v.pack(1, key, value)
		}
		if k, ok := v.find(data, key, typ); ok {
			return v.pack(1, data[k], data[k+1])
		}
	}
	return v.pack(0, 0, 0)
}

// The iterator stores a NaN ordinal because deletion can change array
// positions. Within a step, keep the position too, until a write or a
// different iterator invalidates it. The cursor is never part of a state.
type nanCursor struct {
	iter, ordinal int64
	next          int
}

func (v *executor) nextNaN(it, ordinal int64, typ types.Type, data []int64) int64 {
	c := &v.nan
	if c.iter != it || c.ordinal != ordinal {
		*c = nanCursor{iter: it}
	}
	for c.next < len(data) {
		k := c.next
		c.next += 2
		if !v.sameKey(typ, data[k], data[k]) {
			c.ordinal++
			if c.ordinal > ordinal {
				return data[k+1]
			}
		}
	}
	panic(modelruntime.Limitation("internal error: missing NaN map entry"))
}
