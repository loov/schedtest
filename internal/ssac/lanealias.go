package ssac

import (
	"go/token"
	"go/types"

	"golang.org/x/tools/go/ssa"
)

// These replacements belong to one expansion. The same callback can
// address different columns at different call sites.
type laneBindings struct {
	values map[ssa.Value]ssa.Value
	stores map[*ssa.Store]bool
}

// The only accepted address helper selects one element and returns
// its address. In particular it cannot write the slot, change the
// index or suspend before returning.
func (s *setup) laneAddress(call *ssa.Call, index map[ssa.Value]bool, column map[ssa.Value]int) (*ssa.IndexAddr, int) {
	fn, ok := call.Call.Value.(*ssa.Function)
	if !ok || len(fn.Blocks) != 1 || len(fn.Params) != 2 || len(call.Call.Args) != 2 || len(fn.FreeVars) != 0 {
		return nil, 0
	}
	decl := fn
	if orig := fn.Origin(); orig != nil {
		decl = orig
	}
	if decl.Pkg != s.root.Pkg || s.intrinsic == nil || s.intrinsic(fn) {
		return nil, 0
	}
	var addr *ssa.IndexAddr
	for _, ins := range fn.Blocks[0].Instrs {
		switch x := ins.(type) {
		case *ssa.DebugRef:
		case *ssa.IndexAddr:
			if addr != nil {
				return nil, 0
			}
			addr = x
		case *ssa.Return:
			if addr == nil || len(x.Results) != 1 || x.Results[0] != addr {
				return nil, 0
			}
			for i, p := range fn.Params {
				id, ok := column[call.Call.Args[i]]
				if ok && addr.X == p && addr.Index == fn.Params[1-i] && index[call.Call.Args[1-i]] {
					s.charge(call, len(fn.Blocks[0].Instrs))
					return addr, id
				}
			}
			return nil, 0
		default:
			return nil, 0
		}
	}
	return nil, 0
}

// Track a single initialization in the entry block of each local
// carrying an index or slot address. A whole-record load must see
// every field initialized. Final use checking rejects any other
// writes, address escapes and loads before initialization.
type laneLocals map[ssa.Value]map[int]ssa.Value

// Field -1 denotes a direct load or store of the entire local.
func laneCell(addr ssa.Value) (*ssa.Alloc, int) {
	if f, ok := addr.(*ssa.FieldAddr); ok {
		a, _ := f.X.(*ssa.Alloc)
		return a, f.Field
	}
	a, _ := addr.(*ssa.Alloc)
	return a, -1
}

func (l laneLocals) store(x *ssa.Store, index map[ssa.Value]bool, fold map[ssa.Value]ssa.Value) bool {
	a, i := laneCell(x.Addr)
	if a == nil || x.Block().Index != 0 {
		return false
	}
	if i < 0 && l[x.Val] != nil {
		if _, record := x.Val.Type().(*types.Struct); !record || l[a] != nil {
			return false
		}
		l[a] = l[x.Val]
		fold[a] = nil
		return true
	}
	if i >= 0 {
		if _, ok := a.Type().(*types.Pointer).Elem().(*types.Struct); !ok {
			return false
		}
	}
	_, slot := fold[x.Val].(*ssa.IndexAddr)
	if l[a][i] != nil || !index[x.Val] && !slot {
		return false
	}
	if l[a] == nil {
		l[a] = map[int]ssa.Value{}
	}
	l[a][i] = x.Val
	fold[a], fold[x.Addr] = nil, nil
	return true
}

func (l laneLocals) load(x *ssa.UnOp, index map[ssa.Value]bool, fold map[ssa.Value]ssa.Value) {
	if x.Op != token.MUL {
		return
	}
	a, i := laneCell(x.X)
	fields := l[a]
	if fields == nil {
		return
	}
	if r, ok := x.Type().(*types.Struct); ok && i < 0 {
		if len(fields) == r.NumFields() {
			l[x] = fields
			fold[x] = nil
		}
		return
	}
	v := fields[i]
	if v == nil {
		return
	}
	fold[x.X] = nil
	if index[v] {
		index[x] = true
		fold[x] = nil
	} else {
		fold[x] = fold[v]
	}
}
