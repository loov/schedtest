package compiler

import (
	"fmt"
	"go/token"
	"go/types"
	"slices"
	"strings"

	"golang.org/x/tools/go/ssa"
)

// SimpleFormat excludes dynamic widths, repeated indices and large fields.
// The model caps the output of fmt separately from ordinary strings.
func SimpleFormat(format string) bool {
	if len(format) > 1<<16 {
		return false
	}
	for {
		_, tail, ok := strings.Cut(format, "%")
		if !ok {
			return true
		}
		if len(tail) == 0 || !strings.ContainsRune("%vTtbcdoOqxXUs", rune(tail[0])) {
			return false
		}
		format = tail[1:]
	}
}

func privateArgs(omit map[ssa.Instruction]bool, operand ssa.Value, use ssa.Instruction, call *ssa.Call) []*ssa.Store {
	if c, ok := operand.(*ssa.Const); ok && c.IsNil() {
		return nil
	}
	view, stores := LiteralArgs(operand, use)
	if view == nil {
		fail(call.Parent(), call, "need private formatting arguments")
	}
	OmitLiteral(view, stores, omit)
	return stores
}

// LiteralArgs recovers a full slice with a private backing and one consuming
// instruction. Leave it intact until the caller has also checked
// the stored values and decided to omit the literal.
func LiteralArgs(operand ssa.Value, use ssa.Instruction) (*ssa.Slice, []*ssa.Store) {
	view, ok := operand.(*ssa.Slice)
	if !ok || view.Low != nil || view.High != nil || view.Max != nil || onlyUser(view) != use {
		return nil, nil
	}
	alloc, ok := view.X.(*ssa.Alloc)
	if !ok {
		return nil, nil
	}
	array, ok := alloc.Type().(*types.Pointer).Elem().(*types.Array)
	if !ok || array.Len() > 256 {
		return nil, nil
	}
	args := make([]*ssa.Store, array.Len())
	// Every element must have exactly one store that dominates the
	// call. No other access to the array or its elements is allowed.
	for _, ref := range *alloc.Referrers() {
		if _, debug := ref.(*ssa.DebugRef); debug || ref == view {
			continue
		}
		addr, ok := ref.(*ssa.IndexAddr)
		if !ok {
			return nil, nil
		}
		i, ok := staticIndex(addr.Index)
		if !ok || i >= len(args) || args[i] != nil {
			return nil, nil
		}
		store, ok := onlyUser(addr).(*ssa.Store)
		if !ok || store.Addr != addr || !before(store, use) {
			return nil, nil
		}
		args[i] = store
	}
	for _, v := range args {
		if v == nil {
			return nil, nil
		}
	}
	return view, args
}

// OmitLiteral marks the private storage of a validated argument list.
func OmitLiteral(view *ssa.Slice, stores []*ssa.Store, omit map[ssa.Instruction]bool) {
	omit[view.X.(*ssa.Alloc)], omit[view] = true, true
	for _, store := range stores {
		omit[store.Addr.(*ssa.IndexAddr)], omit[store] = true, true
	}
}

func before(x, y ssa.Instruction) bool {
	if x.Block() != y.Block() {
		return x.Block().Dominates(y.Block())
	}
	ins := x.Block().Instrs
	return slices.Index(ins, x) < slices.Index(ins, y)
}

func onlyUser(v ssa.Value) ssa.Instruction {
	var found ssa.Instruction
	for _, ref := range *v.Referrers() {
		if _, debug := ref.(*ssa.DebugRef); debug {
			continue
		}
		if found != nil {
			return nil
		}
		found = ref
	}
	return found
}

// AssertionPrefix qualifies the assertion payload in a compiled failure.
// Native replay has the same payload without the source location.
func AssertionPrefix(fn *ssa.Function, at token.Pos) string {
	return fmt.Sprintf("%s %s: ", site(fn, at), fn.Name())
}

func panicScalar(v ssa.Value) bool {
	if scalar(v.Type()) {
		return true
	}
	// Constants need no named register or import. Only format the
	// underlying scalar when no user method can affect its text.
	_, literal := v.(*ssa.Const)
	n, named := types.Unalias(v.Type()).(*types.Named)
	return literal && named && n.NumMethods() == 0 && scalar(n.Underlying())
}
