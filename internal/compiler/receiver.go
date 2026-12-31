package compiler

import (
	"fmt"
	"go/token"
	"go/types"
	"slices"

	"golang.org/x/tools/go/ssa"
)

// At a join of boxed value receivers, save the selected concrete type
// and its copy. Unused fields stay zero. Branches with the same type
// share one field and can still merge after assigning equal values.
type receivers struct {
	types  []types.Type
	layout *types.Struct
}

func (r *receivers) index(t types.Type) int {
	return slices.IndexFunc(r.types, func(other types.Type) bool { return types.Identical(t, other) })
}

func (c *compiler) receiverJoin(x *ssa.Phi) bool {
	if _, ok := x.Type().Underlying().(*types.Interface); !ok || c.observers[x.Parent()] || !singleVisit(x.Block()) {
		return false
	}
	r := new(receivers)
	for _, edge := range x.Edges {
		box, ok := edge.(*ssa.MakeInterface)
		if !ok || !c.valueRecord(box.X.Type()) {
			return false
		}
		if r.index(box.X.Type()) < 0 {
			r.types = append(r.types, box.X.Type())
		}
	}
	if len(r.types) == 1 {
		c.concrete[x] = r.types[0]
	} else {
		fields := []*types.Var{types.NewField(token.NoPos, nil, "Kind", types.Typ[types.Int], false)}
		for i, t := range r.types {
			fields = append(fields, types.NewField(token.NoPos, nil, fmt.Sprintf("V%d", i), t.Underlying(), false))
		}
		r.layout = types.NewStruct(fields, nil)
		if c.receivers == nil {
			c.receivers = map[ssa.Value]*receivers{}
		}
		c.receivers[x] = r
	}
	c.variable(x)
	return true
}

func (c *compiler) selectMethod(x *ssa.Call, r *receivers) error {
	var choices []*ssa.Function
	for _, t := range r.types {
		fn := valueMethod(x, t)
		if fn == nil || functionPackage(fn) != c.pkg || fn.Signature.Variadic() || c.replacements[fn] != nil || c.intrinsic != nil && c.intrinsic(fn) {
			return at(x.Parent(), x.Pos(), "need a direct value method on each branch")
		}
		choices = append(choices, fn)
	}
	return c.callSelected(x, choices)
}

// unusedReceiver returns the one method that takes a without ever
// reading or capturing the receiver. Other uses require real storage.
func unusedReceiver(a *ssa.Alloc, target func(*ssa.Call) *ssa.Function) *ssa.Function {
	if !a.Heap {
		return nil
	}
	call, ok := singleUser(a).(*ssa.Call)
	if !ok || len(call.Call.Args) == 0 || call.Call.Args[0] != a {
		return nil
	}
	fn := target(call)
	if fn == nil || fn.Signature.Recv() == nil || len(fn.Blocks) == 0 {
		return nil
	}
	for _, use := range *fn.Params[0].Referrers() {
		if _, debug := use.(*ssa.DebugRef); !debug {
			return nil
		}
	}
	return fn
}
