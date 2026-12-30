package compiler

import (
	"fmt"
	"go/token"
	"go/types"
	"slices"
	"strings"

	"golang.org/x/tools/go/ssa"
)

// The worker owns the row, so an unchanged row needs no saved copy
// across a pause. The other operand is a local literal. Keep its scalar
// operands live until the comparison, including across later choices.
type laneComparison struct {
	base   int
	negate bool
	fields []ssa.Value
}

func (b *body) compareLane(row *ssa.UnOp, r *record) {
	reject := func() { fail(b.fn, row, "need a direct comparison with a scalar-field literal of the same type") }
	var left ssa.Value = row
	box, boxed := onlyUser(row).(*ssa.MakeInterface)
	if boxed {
		left = box
		b.omit[box] = true
	}
	cmp, ok := onlyUser(left).(*ssa.BinOp)
	if !ok || (cmp.Op != token.EQL && cmp.Op != token.NEQ) || cmp.Block() != row.Block() {
		reject()
	}
	right := cmp.Y
	if right == left {
		right = cmp.X
	}
	user := ssa.Instruction(cmp)
	if boxed {
		box, ok := right.(*ssa.MakeInterface)
		if !ok || onlyUser(box) != cmp {
			reject()
		}
		right, user = box.X, box
		b.omit[box] = true
	}
	lit, ok := right.(*ssa.UnOp)
	if !ok || lit.Op != token.MUL || onlyUser(lit) != user || !types.Identical(row.Type(), lit.Type()) {
		reject()
	}
	tmp, ok := lit.X.(*ssa.Alloc)
	if !ok || tmp.Heap || tmp.Block() != cmp.Block() || lit.Block() != cmp.Block() {
		reject()
	}

	// bindLanes has already ruled out indirect writes through an alias
	// or a call. A direct store can still invalidate a previous load.
	code := cmp.Block().Instrs
	start := slices.Index(code, ssa.Instruction(row)) + 1
	end := slices.Index(code, ssa.Instruction(cmp))
	for _, ins := range code[start:end] {
		if store, ok := ins.(*ssa.Store); ok {
			if id, own := b.own[store.Addr]; own && id >= r.slot && id < r.end {
				fail(b.fn, store, "lane record changed after load")
			}
		}
	}

	st := row.Type().Underlying().(*types.Struct)
	c := &laneComparison{base: r.slot, negate: cmp.Op == token.NEQ, fields: make([]ssa.Value, st.NumFields())}
	for i := range c.fields {
		field := st.Field(i)
		if !scalar(field.Type()) || field.Name() == "_" {
			reject()
		}
	}
	for _, ref := range *tmp.Referrers() {
		if _, debug := ref.(*ssa.DebugRef); debug || ref == lit {
			continue
		}
		f, ok := ref.(*ssa.FieldAddr)
		if !ok || c.fields[f.Field] != nil {
			reject()
		}
		store, ok := onlyUser(f).(*ssa.Store)
		if !ok || store.Addr != f || store.Block() != cmp.Block() || !before(store, lit) {
			reject()
		}
		c.fields[f.Field] = store.Val
		b.omit[f], b.omit[store] = true, true
	}
	for i, v := range c.fields {
		if v == nil {
			c.fields[i] = ssa.NewConst(nil, st.Field(i).Type())
		}
	}
	b.omit[row], b.omit[tmp], b.omit[lit] = true, true, true
	b.comparisons[cmp] = c
}

func (c *laneComparison) expression(arg func(ssa.Value) string) string {
	parts := make([]string, len(c.fields))
	for i, v := range c.fields {
		parts[i] = fmt.Sprintf("row.slots.Slot%d==%s", c.base+i, arg(v))
	}
	expr := strings.Join(parts, "&&")
	if c.negate {
		return "!(" + expr + ")"
	}
	return expr
}
