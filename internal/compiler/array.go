package compiler

import (
	"fmt"
	"go/constant"
	"go/token"
	"go/types"
	"math"
	"math/bits"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/tools/go/ssa"
)

// A record with an array field needs independent indices for the row
// and its contents. Choose the layout for the entire record so nested
// fields cannot mix a fixed row with a dynamically addressed column.
func hasArrayField(r *types.Struct) bool {
	for f := range r.Fields() {
		switch t := f.Type().Underlying().(type) {
		case *types.Array:
			return true
		case *types.Struct:
			if !zeroCaseField(f.Type()) && hasArrayField(t) {
				return true
			}
		}
	}
	return false
}

// Keep each field of a record array in a scalar array. All fields of
// an element share the same checked offset, even after a suspension.
func (c *compiler) recordArray(x ssa.Value, v *cell, a *types.Array, record *types.Struct) (*cell, error) {
	if !c.allowRecord(a.Elem()) {
		return nil, at(x.Parent(), x.Pos(), "need an element without type contracts")
	}
	if record.NumFields() == 0 {
		return nil, at(x.Parent(), x.Pos(), "need a nonempty record")
	}
	if hasArrayField(record) {
		// Static row addresses can use ordinary records. Leave the
		// backing unset so dynamic row accesses require managed frames.
		c.elements += a.Len()
		if c.elements > 1<<20 {
			return nil, at(x.Parent(), x.Pos(), "too many setup array elements")
		}
		for i := range a.Len() {
			row, err := c.allocate(x, a.Elem(), fmt.Sprintf("%s[%d]", v.label, i))
			if err != nil {
				return nil, err
			}
			v.members = append(v.members, row)
		}
		return v, nil
	}
	v.initArray(a.Len())
	for i := range v.members {
		v.members[i] = &cell{typ: a.Elem()}
	}
	for f := range record.Fields() {
		storage := f.Type()
		if c.mutex.typ != nil && types.Identical(storage, c.mutex.typ) {
			storage = types.Typ[types.Bool]
		} else if nested, ok := storage.Underlying().(*types.Struct); ok {
			t := types.NewArray(storage, a.Len())
			child, err := c.recordArray(x, &cell{typ: t, label: v.label + "." + f.Name()}, t, nested)
			if err != nil {
				return nil, err
			}
			v.columns = append(v.columns, child.columns...)
			for i, elem := range v.members {
				elem.members = append(elem.members, child.members[i])
			}
			continue
		} else if !scalar(storage) {
			return nil, at(x.Parent(), x.Pos(), "need scalar or mutex record elements")
		}
		col, err := c.allocate(x, types.NewArray(storage, a.Len()), v.label+"."+f.Name())
		if err != nil {
			return nil, err
		}
		v.columns = append(v.columns, col)
		for i, elem := range v.members {
			member := col.member(i)
			member.typ = f.Type()
			elem.members = append(elem.members, member)
		}
	}
	return v, nil
}

// A row can move as a single Go value, even across a shared read
// followed by a separately scheduled write.
func rowValue(t types.Type) bool {
	a, ok := t.Underlying().(*types.Array)
	return ok && arrayElements(a, 64) != 0
}

// Limit the full product, including dimensions whose elements are
// empty arrays. Their addressable rows still consume compiler storage.
func arrayElements(a *types.Array, maxWidth int64) int64 {
	n := int64(1)
	for {
		if a.Len() > maxWidth {
			return 0
		}
		n *= max(a.Len(), 1)
		if n > 4096 {
			return 0
		}
		switch elem := a.Elem().(type) {
		case *types.Basic:
			if scalar(elem) {
				return n
			}
			return 0
		case *types.Array:
			a = elem
		default:
			return 0
		}
	}
}

func (v *cell) initArray(n int64) {
	v.array = true
	v.backing = v
	v.members = make([]*cell, n)
}

// Two actor call sites can pass different arrays to one helper. The
// outer return PC identifies the backing even while a nested call is
// suspended. No address into the snapshot may outlive that call.
func (c *compiler) bindArray(p *ssa.Parameter, old, next *cell) bool {
	fn := p.Parent()
	t, ok := p.Type().Underlying().(*types.Slice)
	if !ok || !scalar(t.Elem()) || len(fn.Blocks) == 0 || !old.array || !next.array {
		return false
	}
	if _, scanned := c.blocks[fn.Blocks[0]]; scanned {
		return false
	}
	for r := range fn.Signature.Results().Variables() {
		if !scalar(r.Type()) {
			return false
		}
	}
	if old != c.arrayParams[p] && !slices.Contains(c.shared, old.backing) {
		return false
	}
	if !slices.Contains(c.shared, next.backing) || !types.Identical(old.backing.typ, next.backing.typ) {
		return false
	}
	n := len(next.backing.members)
	if n > 64 || len(old.members) != n || len(next.members) != n {
		return false
	}
	if c.arrayParams == nil {
		c.arrayParams = map[*ssa.Parameter]*cell{}
	}
	if c.arrayParams[p] == nil {
		v := &cell{typ: next.backing.typ}
		v.initArray(int64(n))
		c.cells[p], c.arrayParams[p] = v, v
	}
	return true
}

func (c *compiler) selectArrays(fn *ssa.Function) error {
	for i, p := range fn.Params {
		v := c.arrayParams[p]
		if v == nil {
			continue
		}
		var selector strings.Builder
		fmt.Fprintf(&selector, "[...]*%s{", c.storageType(v))
		for _, call := range c.calls[fn] {
			a := c.cells[c.arguments(call)[i]]
			if !c.actors[call.Parent()] || a == nil || !slices.Contains(c.shared, a.backing) {
				return at(call.Parent(), call.Pos(), "need a direct array argument from an actor")
			}
			fmt.Fprintf(&selector, "%d:&%s,", c.pc[call], a.backing.reference())
		}
		selector.WriteString("}[s.callers[0]]")
		v.selection = selector.String()
	}
	return nil
}

// All views share the same element cells. Materialize them on demand
// so a large histogram does not need a compiler object for each bucket.
func (v *cell) member(i int) *cell {
	if !v.array {
		return v.members[i]
	}
	a := v.backing
	i += v.offset
	if a.members[i] == nil {
		suffix := "[" + strconv.Itoa(i) + "]"
		a.members[i] = &cell{
			typ:        a.typ.Underlying().(*types.Array).Elem(),
			field:      a.field + suffix,
			label:      a.label + suffix,
			backing:    a,
			local:      a.local,
			private:    a.private,
			indexValue: a.indexValue,
			subscript:  strconv.Itoa(i),
		}
		if rowValue(a.members[i].typ) {
			a.members[i].initArray(a.members[i].typ.Underlying().(*types.Array).Len())
		}
	}
	return a.members[i]
}

func (v *cell) physicalLen() int {
	return ((len(v.members) - 1) >> v.shift) + 1
}

// All element addresses are either materialized members or checked
// offsets. The low bits common to both sets of offsets carry no
// information. Preserve the logical index for bounds and reporting.
func (c *compiler) packArrays() {
	if len(c.appends) > 0 || c.lanes != nil {
		return
	}
	for _, a := range slices.Concat(c.shared, c.locals) {
		if !a.array || len(a.members) <= 64 {
			continue
		}
		indices := a.indices
		for i, child := range a.members {
			if child != nil {
				indices |= uint(i)
			}
		}
		if indices == 0 || indices&1 != 0 {
			continue
		}
		a.shift = bits.TrailingZeros(indices)
		for i, child := range a.members {
			if child != nil {
				child.subscript = strconv.Itoa(i >> a.shift)
				child.field = a.field + "[" + child.subscript + "]"
			}
		}
	}
}

func nonnegative(v ssa.Value, fallback int) int {
	if v == nil {
		return fallback
	}
	if k, ok := v.(*ssa.Const); ok {
		if i, ok := constant.Int64Val(normalized(k).Value); ok && i >= 0 && int64(int(i)) == i {
			return int(i)
		}
	}
	return -1
}

func (c *compiler) bound(v ssa.Value, fallback int) int {
	if call, ok := v.(*ssa.Call); ok {
		if n, ok := c.size(call); ok {
			return n
		}
	}
	if v != nil {
		if k := c.known(v); k != nil {
			return nonnegative(k, -1)
		}
	}
	return nonnegative(v, fallback)
}

// A fixed view borrows the backing's members. Capacity matters even
// when a subsequent slice extends beyond the end of the current view.
func (c *compiler) view(x *ssa.Slice) bool {
	base := c.cells[x.X]
	if base == nil || !base.array || base.length != nil {
		return false
	}
	lo, hi, end := c.bound(x.Low, 0), c.bound(x.High, len(base.members)), c.bound(x.Max, cap(base.members))
	if lo < 0 || lo > hi || hi > end || end > cap(base.members) {
		return false
	}
	c.cells[x] = &cell{
		typ:        x.Type(),
		array:      true,
		backing:    base.backing,
		local:      base.local,
		indexValue: base.indexValue,
		field:      base.field,
		offset:     base.offset + lo,
		members:    base.members[lo:hi:end],
	}
	return true
}

func (c *compiler) size(x *ssa.Call) (int, bool) {
	op, ok := x.Call.Value.(*ssa.Builtin)
	if !ok || len(x.Call.Args) != 1 {
		return 0, false
	}
	v := c.cells[x.Call.Args[0]]
	if v == nil || !v.array {
		return 0, false
	}
	switch op.Object() {
	case types.Universe.Lookup("len"):
		if v.length != nil {
			return 0, false
		}
		return len(v.members), true
	case types.Universe.Lookup("cap"):
		return cap(v.members), true
	}
	return 0, false
}

func (c *compiler) within(v ssa.Value, n int) bool {
	if i := nonnegative(v, -1); i >= 0 {
		return i < n
	}
	switch x := v.(type) {
	case *ssa.Call:
		if fn := x.Call.StaticCallee(); fn != nil {
			switch fn.Object() {
			case c.index:
				return len(c.entries) <= n
			case c.choose:
				count := nonnegative(x.Call.Args[2], -1)
				return count > 0 && count <= n
			}
		}
	case *ssa.BinOp:
		if x.Op == token.MUL && n > 0 && types.Identical(x.Type().Underlying(), types.Typ[types.Int]) {
			if factor := nonnegative(x.Y, -1); factor > 0 {
				return c.within(x.X, (n-1)/factor+1)
			}
		}
		if x.Op == token.AND {
			mask := nonnegative(x.Y, -1)
			return mask >= 0 && mask < n
		}
	}
	return false
}

func (c *compiler) validIndex(x *ssa.IndexAddr, n int) bool {
	if phi, ok := x.Index.(*ssa.Phi); ok {
		limit := c.bound(loopIndexLimit(phi, x.Block()), -1)
		return limit >= 0 && limit <= n
	}
	return c.within(x.Index, n)
}

// A dynamic address is a checked offset. Keep the offset live across
// a pause, never a Go pointer into the snapshot being copied.
func (c *compiler) indexAddress(x *ssa.IndexAddr) bool {
	if c.cells[x] != nil || c.vars[x.X] == "" && c.address(x) != nil {
		return true
	}
	base := c.cells[x.X]
	if base == nil || !base.array || base.length != nil || !scalar(x.Index.Type()) || c.observers[x.Parent()] && !c.validIndex(x, len(base.members)) {
		return false
	}
	elem := x.Type().Underlying().(*types.Pointer).Elem()
	for _, use := range *x.Referrers() {
		switch u := use.(type) {
		case *ssa.DebugRef:
		case *ssa.Return:
			if !scalar(elem) || len(u.Results) != 1 {
				return false
			}
		case *ssa.Call:
			if !scalar(elem) || u.Call.StaticCallee() == nil {
				return false
			}
		case *ssa.FieldAddr:
			if u.X != x || len(base.backing.columns) == 0 {
				return false
			}
		case *ssa.Slice:
			if u.X != x || !rowValue(elem) {
				return false
			}
		case *ssa.IndexAddr:
			if u.X != x || !rowValue(elem) {
				return false
			}
		case *ssa.Store:
			if c.omit[u] || c.refs.slots[u.Addr] {
				continue
			}
			if u.Val == x && len(base.backing.columns) > 0 {
				if _, ok := u.Addr.(*ssa.Alloc); ok {
					continue
				}
			}
			if u.Addr != x {
				return false
			}
		case *ssa.UnOp:
			if u.Op != token.MUL {
				return false
			}
		default:
			return false
		}
	}
	// An unknown multiplier sets every bit, disabling packing.
	factor := -1
	if mul, ok := x.Index.(*ssa.BinOp); ok && mul.Op == token.MUL {
		factor = nonnegative(mul.Y, -1)
	}
	base.backing.indices |= uint(base.offset) | uint(factor)
	c.variable(x)
	element := func(a *cell, t types.Type) *cell {
		return &cell{
			typ:        t,
			backing:    a.backing,
			local:      a.backing.local,
			private:    a.backing.private,
			subscript:  c.vars[x],
			indexValue: x,
			field:      fmt.Sprintf("%s[%s]", a.field, c.vars[x]),
		}
	}
	dst := element(base, elem)
	if len(base.backing.columns) != 0 {
		if len(base.backing.members) == 0 {
			return false
		}
		// The static row has the field tree and the backing column of
		// each leaf. Replace its constant offset with the checked index.
		var fields func(*cell, *cell)
		fields = func(dst, row *cell) {
			for _, f := range row.members {
				if f.backing != nil {
					dst.members = append(dst.members, element(f.backing, f.typ))
				} else {
					child := &cell{typ: f.typ}
					fields(child, f)
					dst.members = append(dst.members, child)
				}
			}
		}
		fields(dst, base.backing.member(0))
	}
	if rowValue(elem) {
		dst.initArray(elem.Underlying().(*types.Array).Len())
	}
	c.cells[x] = dst
	return true
}

func (c *compiler) emitIndex(x *ssa.IndexAddr) {
	if c.vars[x] == "" {
		return
	}
	base := c.cells[x.X]
	c.line("{")
	i := c.operand(x.Index, "index")
	if !c.validIndex(x, len(base.members)) {
		c.line("if uint64(%s)>=%d{", i, len(base.members))
		f := fault{
			panicType: "runtime.boundsError",
			text:      AssertionPrefix(x.Parent(), x.Pos()) + "runtime error: index out of range [",
			suffix:    "] with length " + strconv.Itoa(len(base.members)),
			negative:  "]",
		}
		c.payloadFault(f, x.Index, i)
		c.line("}")
	}
	c.line("%s=(%d+int(%s))>>%d", c.vars[x], base.offset, i, base.backing.shift)
	c.line("}")
}

// A helper that always points into the same backing needs only the
// physical offset. Pass it by value so forwarding, aliasing and a
// recursive call all use the ordinary argument and spill machinery.
func (c *compiler) bindElement(p ssa.Value, v *cell) bool {
	if !scalar(v.typ) || v.backing == nil || v.backing.indexValue != nil {
		return false
	}
	if old := c.cells[p]; old != nil {
		return old.indexValue == p && old.backing == v.backing
	}
	if !elementUses(p) {
		return false
	}
	c.variable(p)
	c.cells[p] = &cell{
		typ:        v.typ,
		backing:    v.backing,
		local:      v.backing.local,
		indexValue: p,
		subscript:  c.vars[p],
		field:      fmt.Sprintf("%s[%s]", v.backing.field, c.vars[p]),
	}
	return true
}

func elementUses(p ssa.Value) bool { return addressUses(p, false, nil) }

func addressUses(p ssa.Value, allowReturn bool, slots map[ssa.Value]bool) bool {
	_, lookup := p.(*ssa.Lookup)
	for _, user := range *p.Referrers() {
		switch x := user.(type) {
		case *ssa.DebugRef:
		case *ssa.Call:
			if lookup || allowReturn && x.Call.StaticCallee() == nil {
				return false
			}
		case *ssa.Return:
			if lookup || !allowReturn {
				return false
			}
		case *ssa.BinOp:
			if (x.Op != token.EQL && x.Op != token.NEQ) || lookup && nilOperand(x) != p || !lookup && !allowReturn {
				return false
			}
		case *ssa.Store:
			if x.Addr != p && (lookup || !slots[x.Addr]) {
				return false
			}
		case *ssa.UnOp:
			if x.Op != token.MUL {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// A returned address is an offset when every exit indexes the same
// backing array. Check this after binding the helper's parameters.
func (c *compiler) elementResult(call *ssa.Call, fn *ssa.Function) bool {
	ptr, ok := call.Type().Underlying().(*types.Pointer)
	if !ok || !scalar(ptr.Elem()) {
		return false
	}
	var backing *cell
	for _, b := range fn.Blocks {
		ret, ok := b.Instrs[len(b.Instrs)-1].(*ssa.Return)
		if !ok {
			continue
		}
		index, ok := ret.Results[0].(*ssa.IndexAddr)
		if !ok {
			return false
		}
		base := c.cells[index.X]
		if base == nil || !base.array || base.length != nil || backing != nil && base.backing != backing {
			return false
		}
		backing = base.backing
	}
	return backing != nil && c.bindElement(call, &cell{typ: ptr.Elem(), backing: backing})
}

// A one-element view used only through its first element needs one
// saved offset. Check the slice at its own position, even when the
// element access follows a suspension.
func (c *compiler) elementView(x *ssa.Slice) bool {
	base := c.cells[x.X]
	if base == nil || !base.array || base.length != nil || base.backing.indexValue != nil || c.observers[x.Parent()] {
		return false
	}
	if _, ok := x.X.Type().Underlying().(*types.Slice); !ok {
		return false
	}
	t := x.Type().Underlying().(*types.Slice).Elem()
	if !scalar(t) || x.Low == nil || !types.Identical(x.Low.Type().Underlying(), types.Typ[types.Int]) {
		return false
	}
	for _, end := range []ssa.Value{x.High, x.Max} {
		add, ok := end.(*ssa.BinOp)
		if !ok || add.Op != token.ADD || add.X != x.Low || nonnegative(add.Y, -1) != 1 {
			return false
		}
	}
	var indices []*ssa.IndexAddr
	for _, use := range *x.Referrers() {
		if _, debug := use.(*ssa.DebugRef); debug {
			continue
		}
		idx, ok := use.(*ssa.IndexAddr)
		if !ok || idx.X != x || nonnegative(idx.Index, -1) != 0 || !elementUses(idx) {
			return false
		}
		indices = append(indices, idx)
	}
	base.backing.indices = ^uint(0)
	c.variable(x)
	v := &cell{
		typ:        t,
		backing:    base.backing,
		local:      base.local,
		indexValue: x,
		subscript:  c.vars[x],
		field:      fmt.Sprintf("%s[%s]", base.backing.field, c.vars[x]),
	}
	c.cells[x] = v
	for _, idx := range indices {
		c.cells[idx] = v
	}
	return true
}

func (c *compiler) emitElementView(x *ssa.Slice) {
	base := c.cells[x.X]
	limit := cap(base.members)
	prefix := AssertionPrefix(x.Parent(), x.Pos()) + "runtime error: slice bounds out of range ["
	lo, end := c.expr(x.Low), c.expr(x.Max)
	c.line("_=%s", c.expr(x.High))
	c.line("if uint(%s)>%d{", end, limit)
	c.payloadFault(fault{
		panicType: "runtime.boundsError",
		text:      prefix + "::",
		suffix:    "] with capacity " + strconv.Itoa(limit),
		negative:  "]",
	}, x.Max, end)
	c.line("}")
	c.line("if %s<0{", lo)
	c.payloadFault(fault{panicType: "runtime.boundsError", text: prefix, negative: "::]"}, x.Low, lo)
	c.line("}")
	c.line("%s=%d+%s", c.vars[x], base.offset, lo)
}

// A discarded view still evaluates the bounds and can unwind a defer.
// Its backing needs no new slice header in the snapshot.
func (c *compiler) discardedSlice(x *ssa.Slice) bool {
	base := c.cells[x.X]
	if c.observers[x.Parent()] || base == nil || !base.array || base.length != nil {
		return false
	}
	for _, use := range *x.Referrers() {
		if _, debug := use.(*ssa.DebugRef); !debug {
			return false
		}
	}
	return true
}

func (c *compiler) emitSliceGuard(x *ssa.Slice) {
	base := c.cells[x.X]
	c.line("{")
	i := 0
	bad, failure := sliceGuard(x, len(base.members), cap(base.members), func(v ssa.Value) string {
		i++
		return c.operand(v, "bound"+strconv.Itoa(i))
	})
	typ := "runtime.boundsError"
	if IsMakeSlice(x) {
		typ = "runtime.errorString"
	}
	c.line("if %s{", bad)
	c.textPayload = true
	c.saveFault(fault{printed: true, panicType: typ}, func() { c.line("s.text=%s.Error()", failure) })
	c.line("}}")
}

// Converting a slice to a string copies its elements in one operation.
// Even a constant view reads every element, including positions that
// have no explicit index instruction.
func (c *compiler) stringView(x *ssa.Convert) bool {
	t, ok := x.X.Type().Underlying().(*types.Slice)
	if !ok || !textType(x.Type()) || c.observers[x.Parent()] || c.cleanup(x.Parent()) {
		return false
	}
	if !types.Identical(t.Elem(), types.Typ[types.Uint8]) && !types.Identical(t.Elem(), types.Typ[types.Int32]) {
		return false
	}
	v := c.cells[x.X]
	if v == nil || !v.array || v.length != nil || v.backing.field == "" {
		return false
	}
	v.backing.indices = ^uint(0)
	return true
}

func builtin(c *ssa.Call) string {
	if fn, ok := c.Call.Value.(*ssa.Builtin); ok {
		return fn.Name()
	}
	return ""
}

// Generic instantiation can leave an integral float or complex
// constant behind an integer SSA type. Int64Val requires an Int.
func integerValue(c *ssa.Const) (int64, bool) {
	t, ok := c.Type().Underlying().(*types.Basic)
	if !ok || t.Info()&types.IsInteger == 0 || c.Value == nil {
		return 0, false
	}
	return constant.Int64Val(constant.ToInt(c.Value))
}

func staticIndex(v ssa.Value) (int, bool) {
	c, ok := v.(*ssa.Const)
	if !ok {
		return 0, false
	}
	n, ok := integerValue(c)
	return int(n), ok && n >= 0 && n <= math.MaxInt
}
