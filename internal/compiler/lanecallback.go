package compiler

import (
	"go/constant"
	"go/token"

	"golang.org/x/tools/go/ssa"
)

// A setup callback can use a worker's index and columns if the only
// observable effect is access to its own slots or the opposite
// slots in a pair. Prove this before packing the rows. Specialize each call
// separately since another call can pass a different column.
func (s *setup) laneCallback(call *ssa.Call, indices map[ssa.Value]bool, columns map[ssa.Value]int, used map[int]bool) bool {
	// InferLanes examines the original actor, where the subscript
	// must be direct. Only explicit lanes can use the callback proof.
	if s.lanes.inferred {
		return false
	}
	b := s.lanes.workers
	fn, ok := b.bound[call.Call.Value].(*ssa.Function)
	if !ok || len(fn.Params) != len(call.Call.Args) {
		return false
	}
	index := map[ssa.Value]bool{}
	column := map[ssa.Value]int{}
	for i, arg := range call.Call.Args {
		if id, ok := columns[arg]; ok && s.arrays[id] == nil {
			column[fn.Params[i]] = id
		} else if indices[arg] {
			index[fn.Params[i]] = true
		} else if !scalar(arg.Type()) {
			return false
		}
	}
	if len(column) == 0 || len(index) == 0 {
		return false
	}

	// A nil replacement erases an expression whose uses are themselves
	// folded. No index or column may reach an ordinary instruction.
	fold := map[ssa.Value]ssa.Value{}
	stores := map[*ssa.Store]bool{}
	locals := laneLocals{}
	own := func(v ssa.Value, x *ssa.IndexAddr, id int) {
		addr := *x
		fold[v] = &addr
		b.own[&addr] = id
		used[id] = true
	}
	single := map[ssa.Value]int{}
	for _, block := range fn.DomPreorder() {
		s.charge(call, len(block.Instrs))
		for _, ins := range block.Instrs {
			switch x := ins.(type) {
			case *ssa.Store:
				if locals.store(x, index, fold) {
					stores[x] = true
				}
			case *ssa.UnOp:
				locals.load(x, index, fold)
			case *ssa.ChangeType:
				if index[x.X] && integer(x.Type().Underlying()) {
					index[x], fold[x] = true, nil
				}
			case *ssa.Convert:
				// All lane indices fit in even the smallest integer type.
				if index[x.X] && integer(x.Type().Underlying()) {
					index[x], fold[x] = true, nil
				}
			case *ssa.Call:
				if addr, id := s.laneAddress(x, index, column); addr != nil {
					own(x, addr, id)
				} else if builtin(x) == "len" || builtin(x) == "cap" {
					if _, ok := column[x.Call.Args[0]]; ok {
						fold[x] = ssa.NewConst(constant.MakeInt64(int64(s.lanes.n)), x.Type())
					}
				}
			case *ssa.BinOp:
				// Every worker is inside the declared full slice.
				if index[x.X] && (x.Op == token.LSS || x.Op == token.GEQ) {
					if n, ok := staticIndex(fold[x.Y]); ok && n == s.lanes.n {
						fold[x] = ssa.NewConst(constant.MakeBool(x.Op == token.LSS), x.Type())
					}
				}
			case *ssa.Slice:
				// As in the model, require both length and capacity
				// to be one. A two-index slice retains other slots.
				id, ok := column[x.X]
				if !ok || !index[x.Low] || !afterIndex(x.High, index) ||
					!afterIndex(x.Max, index) {
					continue
				}
				single[x] = id
				fold[x], fold[x.High], fold[x.Max] = nil, nil, nil
			case *ssa.IndexAddr:
				id, ok := column[x.X]
				if !ok {
					id, ok = single[x.X]
					if i, known := staticIndex(x.Index); !ok || !known || i != 0 {
						continue
					}
				} else if s.lanes.peerIndex(x, index, func(op *ssa.BinOp) { fold[op] = nil }) {
					addr := *x
					s.lanes.bindPeer(&addr, id)
					fold[x] = &addr
					used[id] = true
					continue
				} else if !index[x.Index] {
					continue
				}
				own(x, x, id)
			}
		}
	}
	for addr, replacement := range fold {
		if _, ok := replacement.(*ssa.IndexAddr); !ok {
			continue
		}
		for _, use := range *addr.Referrers() {
			switch u := use.(type) {
			case *ssa.DebugRef:
				continue
			case *ssa.UnOp:
				if u.Op == token.MUL {
					continue
				}
			case *ssa.Store:
				if stores[u] || u.Addr == addr && scalar(u.Val.Type()) {
					continue
				}
			}
			fail(fn, use, "escaping callback element address")
		}
	}
	check := func(v ssa.Value) {
		for _, use := range *v.Referrers() {
			if _, debug := use.(*ssa.DebugRef); debug {
				continue
			}
			if store, ok := use.(*ssa.Store); ok && stores[store] {
				continue
			}
			x, _ := use.(ssa.Value)
			if _, ok := fold[x]; !ok {
				fail(fn, use, "escaping callback index or slice")
			}
		}
	}
	for _, v := range fn.Params {
		if _, ok := column[v]; ok || index[v] {
			check(v)
		}
	}
	for v, replacement := range fold {
		if replacement == nil {
			check(v)
		}
	}
	if b.laneCalls == nil {
		b.laneCalls = map[*ssa.Call]*laneBindings{}
	}
	b.laneCalls[call] = &laneBindings{values: fold, stores: stores}
	return true
}

// The largest possible lane index is 63. Adding one still fits
// after any of the integer conversions accepted for an index.
func afterIndex(v ssa.Value, index map[ssa.Value]bool) bool {
	add, ok := v.(*ssa.BinOp)
	if !ok || add.Op != token.ADD || !index[add.X] {
		return false
	}
	n, ok := staticIndex(add.Y)
	return ok && n == 1
}
