package typed

import (
	"go/token"
	"go/types"
	"slices"

	"golang.org/x/tools/go/ssa"
)

// A worker can pass its index to a synchronous helper if the result
// depends on row contents alone. Track the few expressions that can
// still distinguish positions. No such value may survive a pause.
type rowValueKind byte

const (
	unknownRow rowValueKind = iota
	uniformValue
	rowNumber
	rowEnd
	oppositeRow
	rowColumn
	rowWindow
	rowAddress
)

func (c *compiler) rowReader(call *ssa.Call, indices map[ssa.Value]bool) bool {
	if c.memory || len(c.dispatch[call]) > 0 || !scalar(call.Type()) {
		return false
	}
	args := make([]rowValueKind, len(call.Call.Args))
	for i, a := range call.Call.Args {
		switch {
		case indices[a]:
			args[i] = rowNumber
		case slices.Contains(c.lanes.columns, c.cells[a]):
			args[i] = rowColumn
		default:
			return false
		}
	}
	return c.readRows(call, args, uniformValue)
}

func (c *compiler) readRows(call *ssa.Call, args []rowValueKind, result rowValueKind) bool {
	fn := c.callee(call)
	if fn == nil || len(fn.FreeVars) != 0 || !slices.Contains(c.calls[fn], call) || len(fn.Params) != len(args) {
		return false
	}
	// Each direct call in the worker is checked with its own arguments.
	// Nested address helpers need a single, acyclic incoming path.
	if len(c.calls[fn]) > 1 && slices.ContainsFunc(c.calls[fn], func(x *ssa.Call) bool { return !c.actors[x.Parent()] }) {
		return false
	}
	kinds := map[ssa.Value]rowValueKind{}
	for i, p := range fn.Params {
		kinds[p] = args[i]
	}
	kind := func(v ssa.Value) rowValueKind {
		if _, ok := v.(*ssa.Const); ok {
			return uniformValue
		}
		return kinds[v]
	}
	for _, b := range fn.DomPreorder() {
		for _, ins := range c.code(b) {
			if c.gates[ins] {
				return false
			}
			if c.omit[ins] {
				continue
			}
			switch x := ins.(type) {
			case *ssa.DebugRef, *ssa.Jump:
			case *ssa.Phi:
				if !types.Identical(x.Type(), types.Typ[types.Bool]) {
					return false
				}
				kinds[x] = uniformValue
			case *ssa.If:
				if kind(x.Cond) != uniformValue {
					return false
				}
			case *ssa.Return:
				if len(x.Results) != 1 || kind(x.Results[0]) != result {
					return false
				}
			case *ssa.ChangeType:
				kinds[x] = kind(x.X)
			case *ssa.Convert:
				if kind(x.X) != rowNumber {
					return false
				}
				// Every integer type can hold all 64 possible row numbers.
				kinds[x] = rowNumber
			case *ssa.BinOp:
				a, b := kind(x.X), kind(x.Y)
				switch {
				case a == uniformValue && b == uniformValue:
					kinds[x] = uniformValue
				case a == rowNumber && x.Op == token.GEQ && c.bound(x.Y, -1) >= c.lanes.count:
					kinds[x] = uniformValue
				case a == rowNumber && x.Op == token.ADD && nonnegative(x.Y, -1) == 1:
					kinds[x] = rowEnd
				case c.lanes.count == 2 && (b == rowNumber && x.Op == token.SUB && nonnegative(x.X, -1) == 1 || a == rowEnd && x.Op == token.REM && nonnegative(x.Y, -1) == 2):
					kinds[x] = oppositeRow
				case c.lanes.count == 2 && a == rowNumber && x.Op == token.XOR && nonnegative(x.Y, -1) == 1:
					kinds[x] = oppositeRow
				default:
					return false
				}
			case *ssa.Slice:
				if kind(x.X) != rowColumn || kind(x.Low) != rowNumber || kind(x.High) != rowEnd || kind(x.Max) != rowEnd {
					return false
				}
				kinds[x] = rowWindow
			case *ssa.IndexAddr:
				switch kind(x.X) {
				case rowColumn:
					if kind(x.Index) != rowNumber && kind(x.Index) != oppositeRow {
						return false
					}
					if kind(x.Index) == oppositeRow {
						c.lanes.sharedRows = true
					}
				case rowWindow:
					if nonnegative(x.Index, -1) != 0 {
						return false
					}
				default:
					return false
				}
				kinds[x] = rowAddress
			case *ssa.Alloc:
				if !scalar(x.Type().(*types.Pointer).Elem()) {
					return false
				}
			case *ssa.Store:
				if kind(x.Addr) == rowAddress && kind(x.Val) == uniformValue {
					continue
				}
				a, ok := x.Addr.(*ssa.Alloc)
				if !ok || kind(x.Val) != rowNumber || kinds[a] != unknownRow {
					return false
				}
				for _, user := range *a.Referrers() {
					if _, read := user.(*ssa.UnOp); read && !c.before(x, user) {
						return false
					}
				}
				kinds[a] = rowNumber
			case *ssa.FieldAddr:
				if v := c.cells[x]; v == nil || !v.private || v.register == nil {
					return false
				}
			case *ssa.UnOp:
				if x.Op != token.MUL {
					return false
				}
				if v := c.cells[x.X]; v != nil && v.private && v.register != nil {
					kinds[x] = kind(v.register)
				} else if kind(x.X) == rowAddress {
					kinds[x] = uniformValue
				} else if kind(x.X) == rowNumber {
					kinds[x] = rowNumber
				} else {
					return false
				}
			case *ssa.Call:
				if _, ok := c.size(x); ok {
					kinds[x] = uniformValue
					continue
				}
				if _, ok := x.Type().Underlying().(*types.Pointer); !ok {
					return false
				}
				inputs := make([]rowValueKind, len(x.Call.Args))
				for i, a := range x.Call.Args {
					inputs[i] = kind(a)
				}
				if !c.readRows(x, inputs, rowAddress) {
					return false
				}
				kinds[x] = rowAddress
			default:
				return false
			}
		}
	}
	return true
}
