package compiler

import (
	"fmt"
	"go/token"
	"go/types"
	"slices"
	"strings"

	"golang.org/x/tools/go/ssa"
)

type assertion struct {
	text   string
	format *ssa.Const
	args   []ssa.Value
}

// Remove the private variadic slice, retaining the scalar operands
// themselves. A later argument can suspend after earlier evaluations.
func (c *compiler) assertion(x *ssa.Call) error {
	args := x.Call.Args
	a := assertion{text: AssertionPrefix(x.Parent(), x.Pos())}
	if x.Call.StaticCallee().Object() == c.fatalf {
		format, ok := literal(args[1])
		if !ok || !simpleFormat(format) {
			return at(x.Parent(), x.Pos(), "need a bounded assertion format")
		}
		a.format = args[1].(*ssa.Const)
	}
	last := args[len(args)-1]
	if k, ok := last.(*ssa.Const); !ok || !k.IsNil() {
		view, stores := literalArgs(last, x)
		if view == nil {
			return at(x.Parent(), x.Pos(), "need private assertion arguments")
		}
		omitLiteral(view, stores, c.omit)
		size := 0
		for _, store := range stores {
			v := assertionOperand(store)
			if v == nil || !scalar(v.Type()) {
				return at(x.Parent(), x.Pos(), "need scalar assertion operands")
			}
			if textType(v.Type()) {
				_, bound, ok := c.formats.Lookup(v)
				if text, isLiteral := literal(v); isLiteral {
					bound, ok = len(text), true
				}
				size += bound
				if !ok || size > 1<<20 {
					return at(x.Parent(), x.Pos(), "need bounded assertion text")
				}
			}
			c.omit[store.Val.(*ssa.MakeInterface)] = true
			a.args = append(a.args, v)
			if view.X.(*ssa.Alloc).Heap {
				c.access(store, "write")
			}
		}
	}
	if a.format == nil && len(a.args) == 1 {
		if text, ok := literal(a.args[0]); ok {
			a.text += text
			a.args = nil
		}
	}
	if len(a.args) > 0 || a.format != nil {
		c.prints = true
	}
	c.failures[x] = a
	return nil
}

func (c *compiler) emitAssertion(a assertion) {
	f := fault{text: a.text, assertion: true}
	if a.format == nil && len(a.args) == 0 {
		c.fail(f)
		return
	}
	c.textPayload = true
	f.printed = true
	var args []string
	for _, v := range a.args {
		args = append(args, fmt.Sprintf("%s(%s)", v.Type().Underlying(), c.expr(v)))
	}
	values := strings.Join(args, ",")
	pkg := Fragment("@fmt")
	c.saveFault(f, func() {
		if a.format != nil {
			c.line("s.text=%s.Sprintf(%s,[]any{%s}...)", pkg, c.expr(a.format), values)
		} else {
			c.line("s.text=%s.Sprintln(%s);s.text=s.text[:len(s.text)-1]", pkg, values)
		}
	})
}

// simpleFormat excludes dynamic widths, repeated indices and large fields.
// The model caps the output of fmt separately from ordinary strings.
func simpleFormat(format string) bool {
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
	view, stores := literalArgs(operand, use)
	if view == nil {
		fail(call.Parent(), call, "need private formatting arguments")
	}
	omitLiteral(view, stores, omit)
	return stores
}

// literalArgs recovers a full slice with a private backing and one consuming
// instruction. Leave it intact until the caller has also checked
// the stored values and decided to omit the literal.
func literalArgs(operand ssa.Value, use ssa.Instruction) (*ssa.Slice, []*ssa.Store) {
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

// omitLiteral marks the private storage of a validated argument list.
func omitLiteral(view *ssa.Slice, stores []*ssa.Store, omit map[ssa.Instruction]bool) {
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
	if basicScalar(v.Type()) {
		return true
	}
	// Constants need no named register or import. Only format the
	// underlying scalar when no user method can affect its text.
	_, literal := v.(*ssa.Const)
	n, named := types.Unalias(v.Type()).(*types.Named)
	return literal && named && n.NumMethods() == 0 && basicScalar(n.Underlying())
}
