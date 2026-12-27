package ssac

import (
	"go/constant"
	"go/token"

	"golang.org/x/tools/go/ssa"
)

// A setup callback can use a worker's index and columns if the only
// observable effect of those arguments is access to the worker's own
// slots. Prove this before packing the rows. Specialize each call
// separately since another call can pass a different column.
func (s *setup) laneCallback(call *ssa.Call, indices map[ssa.Value]bool, columns map[ssa.Value]int, used map[int]bool) bool {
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

	// A nil replacement erases a conversion whose uses are themselves
	// folded. No index or column may reach an ordinary instruction.
	fold := map[ssa.Value]ssa.Value{}
	for _, block := range fn.DomPreorder() {
		s.charge(call, len(block.Instrs))
		for _, ins := range block.Instrs {
			switch x := ins.(type) {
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
				if builtin(x) == "len" || builtin(x) == "cap" {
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
			case *ssa.IndexAddr:
				id, ok := column[x.X]
				if !ok || !index[x.Index] {
					continue
				}
				for _, use := range *x.Referrers() {
					switch u := use.(type) {
					case *ssa.DebugRef:
						continue
					case *ssa.UnOp:
						if u.Op == token.MUL {
							continue
						}
					case *ssa.Store:
						if u.Addr == x && scalar(u.Val.Type()) {
							continue
						}
					}
					fail(fn, use, "escaping callback element address")
				}
				addr := *x
				fold[x] = &addr
				b.own[&addr] = id
				used[id] = true
			}
		}
	}
	check := func(v ssa.Value) {
		for _, use := range *v.Referrers() {
			if _, debug := use.(*ssa.DebugRef); debug {
				continue
			}
			x, _ := use.(ssa.Value)
			if _, ok := fold[x]; !ok {
				fail(fn, use, "escaping callback index or slice")
			}
		}
	}
	for v := range index {
		check(v)
	}
	for v := range column {
		check(v)
	}
	if b.laneCalls == nil {
		b.laneCalls = map[*ssa.Call]map[ssa.Value]ssa.Value{}
	}
	b.laneCalls[call] = fold
	return true
}
