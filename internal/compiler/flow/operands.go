// Package flow analyzes control flow and evaluation order in Go SSA.
package flow

import (
	"cmp"
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"golang.org/x/tools/go/ssa"
)

// Go leaves the order between reading a variable and calling a function
// open when both are operands of the same statement. go/ssa reads from left
// to right. The compiler first runs the calls and receives of the
// statement, keeping their results in temporaries, and evaluates what is
// left of the expression after the last of them. In x + f() it reads x
// after f has returned.
//
// An operation that the compiler also keeps in a temporary, such as a slice
// expression or len, reads its own operands when its turn comes. So an
// operand waits for the later calls inside the closest such operation
// around it, or inside its statement. The operands of && and || and the
// entries of a map literal are evaluated like statements of their own.
//
// The compiler copies some operands early depending on the build flags,
// on inlining or on the size of their type. The model reads those twice and
// refuses the program when the values differ.

// Order holds the changes to the instruction order of one function.
// An Order and its maps are read-only once returned.
type Order struct {
	// blocks holds the instructions of the blocks that evaluate an index
	// before the string or array in go/ssa.
	blocks map[*ssa.BasicBlock][]ssa.Instruction
	// after lists instructions to run after another one, in order. The key
	// can itself be a moved instruction, whose old place it then names.
	after map[ssa.Instruction][]ssa.Instruction
	moved map[ssa.Instruction]bool
	// Copies maps an early copy of an instruction to the original, and
	// Opened gives the position of the operand that it reads.
	Copies map[ssa.Instruction]ssa.Instruction
	Opened map[ssa.Instruction]token.Pos
}

// EmitBlock gives both compilers the same instruction stream. A read
// moved past a phi has to wait for all the phis on that edge.
func (o *Order) EmitBlock(block *ssa.BasicBlock, skip func(ssa.Instruction) bool, emit func(ssa.Instruction)) {
	code := block.Instrs
	if o != nil && o.blocks[block] != nil {
		code = o.blocks[block]
	}
	var results []ssa.Instruction
	for _, ins := range code {
		_, phi := ins.(*ssa.Phi)
		if !phi {
			for _, x := range results {
				emit(x)
			}
			results = nil
		}
		if _, debug := ins.(*ssa.DebugRef); debug || skip != nil && skip(ins) {
			continue
		}
		if o == nil {
			emit(ins)
			continue
		}
		if !o.moved[ins] {
			emit(ins)
		}
		if phi {
			results = append(results, o.after[ins]...)
			continue
		}
		for _, x := range o.after[ins] {
			emit(x)
		}
	}
}

// FixedBlocks returns the instructions in evaluation order and
// the operands the fixed emitter must prove stable.
//
// The fixed emitter can omit an early copy only when it proves the
// checked value cannot change. Keep the original SSA instruction as
// the key for that proof, including inside an expanded helper.
// Shared-memory scheduling also needs early loads, even when their
// values are redundant. Each load is a separate scheduling point.
func (order *Order) FixedBlocks(fn *ssa.Function, keepLoads bool) (map[*ssa.BasicBlock][]ssa.Instruction, []ssa.Instruction) {
	if order == nil {
		return nil, nil
	}
	blocks := make(map[*ssa.BasicBlock][]ssa.Instruction, len(fn.Blocks))
	var checks []ssa.Instruction
	for _, block := range fn.Blocks {
		var code []ssa.Instruction
		order.EmitBlock(block, nil, func(ins ssa.Instruction) {
			if check, ok := ins.(*OperandCheck); ok {
				checks = append(checks, check.Instruction)
				return
			}
			load, _ := ins.(*ssa.UnOp)
			if order.Copies[ins] == nil || keepLoads && load != nil && load.Op == token.MUL {
				code = append(code, ins)
			}
		})
		blocks[block] = code
	}
	return blocks, checks
}

// OperandCheck compares an early copy of an operand with its final value.
type OperandCheck struct {
	ssa.Instruction // reads the final value
	pos             token.Pos
	Late, Early     ssa.Value
}

func (c *OperandCheck) Pos() token.Pos { return c.pos }
func (c *OperandCheck) String() string { return "check operand order" }

func (c *OperandCheck) Operands(rands []*ssa.Value) []*ssa.Value {
	return append(rands, &c.Late, &c.Early)
}

// orderer computes the evaluation order of a function.
type orderer struct {
	needsGoEquality func(types.Type) bool
	fn              *ssa.Function
	blocks          map[*ssa.BasicBlock][]ssa.Instruction
	parent          map[ast.Node]ast.Node
	node            map[token.Pos]ast.Node // by the operator, bracket or keyword that SSA uses
	seq             map[ssa.Instruction]int
	code            []ssa.Instruction // without debug references, each block after its predecessors

	refs    map[ssa.Value]references
	kept    map[token.Pos]bool            // operations whose result the compiler keeps in a temporary
	phis    map[ast.Node]ssa.Instruction  // the results of && and ||
	asserts map[token.Pos]*ssa.TypeAssert // whose result the compiler does not keep
	stores  map[token.Pos]*ssa.MapUpdate
	changes []change // calls and receives, in order

	to map[ssa.Instruction]ssa.Instruction // the call or receive that an instruction waits for
}

// The first debug reference identifies the source expression. A later
// use of the value can still prevent moving an address computation.
type references struct {
	first *ssa.DebugRef
	value bool
}

// change is an instruction that can change memory or let another
// actor do so.
type change struct {
	ins  ssa.Instruction
	node ast.Node
}

// OrderOperands returns nil if every operand can stay where it is.
// needsGoEquality identifies comparisons for which the model must apply
// Go equality semantics instead of comparing register words.
func OrderOperands(fn *ssa.Function, needsGoEquality func(types.Type) bool) (order *Order, err error) {
	defer func() {
		if v := recover(); v != nil {
			fail, ok := v.(*Refusal)
			if !ok {
				panic(v)
			}
			err = fail
		}
	}()
	if !slices.ContainsFunc(fn.Blocks, func(b *ssa.BasicBlock) bool {
		return slices.ContainsFunc(b.Instrs, changesMemory)
	}) {
		return nil, nil
	}
	o := &orderer{fn: fn, needsGoEquality: needsGoEquality, to: map[ssa.Instruction]ssa.Instruction{}}
	o.syntax()
	o.instructions()
	for _, ins := range o.code {
		if !o.timed(ins) {
			continue
		}
		scope := o.scope(o.operand(ins))
		if last := o.last(scope, ins, nil); last != nil {
			o.move(ins, last)
		}
	}
	if len(o.to) == 0 && len(o.blocks) == 0 {
		return nil, nil
	}
	o.moveAddresses()
	return o.result(), nil
}

// changesMemory reports whether ins is a call or receive that can change
// what an earlier operand reads. Calls that SSA adds have no position.
func changesMemory(ins ssa.Instruction) bool {
	switch i := ins.(type) {
	case *ssa.Call:
		return i.Pos().IsValid() && !pureBuiltin(&i.Call)
	case *ssa.UnOp:
		return i.Op == token.ARROW
	}
	return false
}

func pureBuiltin(c *ssa.CallCommon) bool {
	b, ok := c.Value.(*ssa.Builtin)
	if !ok {
		return false
	}
	switch b.Name() {
	case "len", "cap", "min", "max", "real", "imag", "complex":
		return true
	}
	return unsafeBuiltin(c)
}

// unsafeBuiltin reports whether c is an operation of package unsafe. The
// compiler evaluates these with the rest of the expression.
func unsafeBuiltin(c *ssa.CallCommon) bool {
	b, ok := c.Value.(*ssa.Builtin)
	if !ok {
		return false
	}
	switch b.Name() {
	case "Add", "Slice", "SliceData", "String", "StringData":
		return true
	}
	return false
}

func (o *orderer) syntax() {
	o.parent, o.node = map[ast.Node]ast.Node{}, map[token.Pos]ast.Node{}
	var stack []ast.Node
	visit := func(n ast.Node) bool {
		if n == nil {
			stack = stack[:len(stack)-1]
			return true
		}
		if len(stack) > 0 {
			o.parent[n] = stack[len(stack)-1]
		}
		stack = append(stack, n)
		var pos token.Pos
		switch n := n.(type) {
		case *ast.CallExpr:
			pos = n.Lparen
			o.node[n.Rparen] = n
		case *ast.UnaryExpr:
			pos = n.OpPos
		case *ast.BinaryExpr:
			pos = n.OpPos
		case *ast.SliceExpr:
			pos = n.Lbrack
		case *ast.IndexExpr:
			// prepareMapAppends can give it the position of the append.
			pos = n.Lbrack
		case *ast.TypeAssertExpr:
			pos = n.Lparen
		case *ast.CompositeLit:
			pos = n.Lbrace
		case *ast.KeyValueExpr:
			pos = n.Colon
		case *ast.GoStmt:
			pos = n.Go
		case *ast.DeferStmt:
			pos = n.Defer
		}
		if pos.IsValid() && o.node[pos] == nil {
			o.node[pos] = n
		}
		return true
	}
	if body := o.fn.Syntax(); body != nil {
		ast.Inspect(body, visit)
		return
	}
	// A package initializer has no syntax of its own. An expression comes
	// after its operands, so start with the last ones.
	for _, block := range o.fn.Blocks {
		for _, ins := range slices.Backward(block.Instrs) {
			if d, ok := ins.(*ssa.DebugRef); ok && o.parent[d.Expr] == nil {
				ast.Inspect(d.Expr, visit)
			}
		}
	}
}

func (o *orderer) instructions() {
	blocks := AfterPredecessors(o.fn)
	var code, refs int
	for _, block := range blocks {
		for _, ins := range block.Instrs {
			if _, ok := ins.(*ssa.DebugRef); ok {
				refs++
			} else {
				code++
			}
		}
	}
	o.code = make([]ssa.Instruction, 0, code)
	o.seq = make(map[ssa.Instruction]int, code)
	o.refs = make(map[ssa.Value]references, refs)
	o.kept = map[token.Pos]bool{}
	o.phis = map[ast.Node]ssa.Instruction{}
	o.asserts = map[token.Pos]*ssa.TypeAssert{}
	o.stores = map[token.Pos]*ssa.MapUpdate{}
	for _, block := range blocks {
		for _, ins := range o.orderIndexes(block) {
			if d, ok := ins.(*ssa.DebugRef); ok {
				r := o.refs[d.X]
				if r.first == nil {
					r.first = d
				}
				r.value = r.value || !d.IsAddr
				o.refs[d.X] = r
				continue
			}
			o.seq[ins] = len(o.code)
			o.code = append(o.code, ins)
			switch i := ins.(type) {
			case *ssa.Call:
				o.kept[i.Pos()] = !unsafeBuiltin(&i.Call)
			case *ssa.MakeSlice, *ssa.MakeMap, *ssa.MakeChan, *ssa.Slice, *ssa.Panic, *ssa.Alloc:
				o.kept[ins.Pos()] = true
			case *ssa.Convert:
				if isText(i.X.Type()) {
					o.kept[i.Pos()] = true
				}
			case *ssa.Phi:
				if op, ok := o.node[i.Pos()].(*ast.BinaryExpr); ok {
					o.phis[op] = i
				}
			case *ssa.TypeAssert:
				if directInterface(i.AssertedType) && !i.CommaOk {
					o.asserts[i.Pos()] = i
				}
			case *ssa.MapUpdate:
				o.stores[i.Pos()] = i
			}
			if changesMemory(ins) {
				if node := o.node[ins.Pos()]; node != nil {
					o.changes = append(o.changes, change{ins, node})
				}
			}
		}
	}
}

// AfterPredecessors lists the blocks of fn so that, apart from back edges,
// each one comes after the blocks that lead to it.
func AfterPredecessors(fn *ssa.Function) []*ssa.BasicBlock {
	seen := make([]bool, len(fn.Blocks))
	order := make([]*ssa.BasicBlock, 0, len(fn.Blocks))
	var visit func(*ssa.BasicBlock)
	visit = func(b *ssa.BasicBlock) {
		if seen[b.Index] {
			return
		}
		seen[b.Index] = true
		for _, next := range b.Succs {
			visit(next)
		}
		order = append(order, b)
	}
	if fn.Recover != nil {
		visit(fn.Recover)
	}
	visit(fn.Blocks[0])
	slices.Reverse(order)
	return order
}

// orderIndexes returns the instructions of block with the string or array
// value of an index expression before the index, as in Go. go/ssa evaluates
// the index first, which shows when the value contains a call.
func (o *orderer) orderIndexes(block *ssa.BasicBlock) []ssa.Instruction {
	code := block.Instrs
	for at := 0; at < len(code); at++ {
		i, ok := code[at].(*ssa.Index)
		if !ok {
			continue
		}
		e, ok := o.node[i.Pos()].(*ast.IndexExpr)
		if !ok || !keepsResult(e.X) {
			continue
		}
		// The debug reference of the index ends its instructions.
		end := slices.IndexFunc(code[:at], func(ins ssa.Instruction) bool {
			d, ok := ins.(*ssa.DebugRef)
			return ok && d.Expr == ast.Unparen(e.Index)
		})
		first := slices.IndexFunc(code[:max(end, 0)], func(ins ssa.Instruction) bool {
			if d, ok := ins.(*ssa.DebugRef); ok {
				return o.within(d.Expr, e.Index)
			}
			return o.node[ins.Pos()] != nil && o.within(o.node[ins.Pos()], e.Index)
		})
		if first > 0 {
			// The load of a variable has no position, only this reference.
			d, ok := code[first].(*ssa.DebugRef)
			if load, _ := code[first-1].(ssa.Value); ok && load != nil && d.X == load {
				first--
			}
		}
		if first < 0 || slices.ContainsFunc(code[first:at], func(ins ssa.Instruction) bool {
			_, phi := ins.(*ssa.Phi)
			return phi
		}) {
			if !keepsResult(e.Index) {
				continue // the loads wait for the last call
			}
			o.refuse(e.Lbrack, "unsupported call before an index with && or || (assign the operand to a variable first)")
		}
		code = slices.Concat(code[:first], code[end+1:at], code[first:end+1], code[at:])
		if o.blocks == nil {
			o.blocks = map[*ssa.BasicBlock][]ssa.Instruction{}
		}
		o.blocks[block] = code
	}
	return code
}

// keepsResult reports whether e contains an operation that the compiler runs
// before the rest of the statement.
func keepsResult(e ast.Expr) bool {
	found := false
	ast.Inspect(e, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncLit:
			return false
		case *ast.CallExpr, *ast.SliceExpr, *ast.TypeAssertExpr, *ast.CompositeLit, *ast.IndexExpr:
			found = true
		case *ast.UnaryExpr:
			found = found || n.Op == token.ARROW
		}
		return !found
	})
	return found
}

// timed reports whether it matters when ins runs, because it reads memory or
// can panic.
func (o *orderer) timed(ins ssa.Instruction) bool {
	switch i := ins.(type) {
	case *ssa.UnOp:
		return i.Op == token.MUL && !o.unreachable(i.X)
	case *ssa.Lookup:
		return !i.CommaOk
	case *ssa.Convert:
		_, fromSlice := i.X.Type().Underlying().(*types.Slice)
		return fromSlice && isText(i.Type())
	case *ssa.TypeAssert:
		return o.asserts[i.Pos()] == i
	case *ssa.BinOp:
		switch i.Op {
		case token.QUO, token.REM, token.SHL, token.SHR:
			return hasInfo(i.X.Type(), types.IsInteger)
		case token.EQL, token.NEQ:
			return o.needsGoEquality(i.X.Type())
		}
	case *ssa.Index, *ssa.IndexAddr, *ssa.SliceToArrayPointer:
		return true
	case *ssa.FieldAddr:
		return o.literal(i) == nil
	}
	return false
}

// addressRoot returns the variable that contains addr.
func addressRoot(addr ssa.Value) ssa.Value {
	for {
		switch a := addr.(type) {
		case *ssa.FieldAddr:
			addr = a.X
		case *ssa.IndexAddr:
			if _, ok := a.X.Type().Underlying().(*types.Pointer); !ok {
				return a
			}
			addr = a.X
		default:
			return addr
		}
	}
}

// unreachable reports whether no call can reach the variable at addr.
func (o *orderer) unreachable(addr ssa.Value) bool {
	a, ok := addressRoot(addr).(*ssa.Alloc)
	return ok && !a.Heap && o.literal(addr) == nil
}

// literal returns the storage of the composite literal or argument list that
// contains addr, or nil.
func (o *orderer) literal(addr ssa.Value) *ssa.Alloc {
	a, ok := addressRoot(addr).(*ssa.Alloc)
	if !ok {
		return nil
	}
	switch o.node[a.Pos()].(type) {
	case *ast.CompositeLit, *ast.CallExpr:
		return a
	}
	return nil
}

// uses returns the instructions that use x, without debug references.
func (o *orderer) uses(x ssa.Value) []ssa.Instruction {
	var list []ssa.Instruction
	if refs := x.Referrers(); refs != nil {
		for _, ref := range *refs {
			if _, debug := ref.(*ssa.DebugRef); !debug {
				list = append(list, ref)
			}
		}
	}
	return list
}

// operand returns the expression that ins evaluates, or nil for one that
// is not an operand in the source.
func (o *orderer) operand(ins ssa.Instruction) ast.Node {
	x, ok := ins.(ssa.Value)
	if !ok {
		return nil
	}
	if first := o.refs[x].first; first != nil {
		id, ok := first.Expr.(*ast.Ident)
		if !ok {
			return first.Expr
		}
		if sel, ok := o.parent[id].(*ast.SelectorExpr); ok && sel.Sel == id {
			return sel
		}
		// Other names stand for a value from an earlier statement.
		if load, ok := ins.(*ssa.UnOp); ok && load.Pos() == id.Pos() {
			return id
		}
		return nil
	}
	uses := o.uses(x)
	if len(uses) != 1 {
		return nil
	}
	var call *ssa.CallCommon
	switch use := uses[0].(type) {
	case *ssa.Call:
		call = &use.Call
	case *ssa.Go:
		call = &use.Call
	case *ssa.Defer:
		if use.DeferStack == x {
			return nil
		}
		call = &use.Call
	case *ssa.UnOp, *ssa.FieldAddr, *ssa.Field, *ssa.IndexAddr, *ssa.Index, *ssa.Slice, *ssa.SliceToArrayPointer,
		*ssa.MakeInterface, *ssa.ChangeInterface, *ssa.ChangeType, *ssa.Convert, *ssa.TypeAssert, *ssa.MakeClosure, *ssa.BinOp:
		return o.operand(use)
	}
	if call != nil {
		if e, ok := o.node[call.Pos()].(*ast.CallExpr); ok {
			return e.Fun
		}
	}
	return nil
}

// scope returns the closest node around an operand that determines when the
// compiler reads it, or nil if the operand keeps its place.
func (o *orderer) scope(e ast.Node) ast.Node {
	if call, _ := o.fusedKey(e); call != nil {
		return call
	}
	for e != nil {
		switch p := o.parent[e].(type) {
		case *ast.CallExpr:
			if fused := fusedAppend(p); fused != nil && ast.Unparen(p.Args[0]) == ast.Unparen(e.(ast.Expr)) {
				return nil // see orderMapAppends
			}
			if o.kept[p.Lparen] {
				return p
			}
		case *ast.UnaryExpr:
			if p.Op == token.ARROW {
				return p
			}
		case *ast.SliceExpr:
			// Bounds are copied one by one, except for plain variables.
			if _, variable := ast.Unparen(e.(ast.Expr)).(*ast.Ident); e != p.X && !variable {
				return e
			}
			return p
		case *ast.TypeAssertExpr:
			if p.Type == nil {
				return e
			}
			if o.asserts[p.Lparen] == nil {
				return p
			}
		case *ast.BinaryExpr:
			if p.Op == token.LAND || p.Op == token.LOR {
				return e
			}
		case *ast.KeyValueExpr:
			if o.stores[p.Colon] != nil {
				return p
			}
		case *ast.AssignStmt:
			if len(p.Rhs) == 1 && e == p.Lhs[0] {
				if call, ok := ast.Unparen(p.Rhs[0]).(*ast.CallExpr); ok && fusedAppend(call) != nil {
					return nil
				}
			}
			// A select reads its channels and values one by one.
			if clause, ok := o.parent[p].(*ast.CommClause); ok && clause.Comm == p && slices.Contains(p.Rhs, e.(ast.Expr)) {
				return e
			}
			return p
		case *ast.SendStmt:
			if clause, ok := o.parent[p].(*ast.CommClause); ok && clause.Comm == p {
				return e
			}
			return p
		case *ast.GoStmt, *ast.DeferStmt, *ast.ReturnStmt, *ast.ExprStmt, *ast.IncDecStmt, *ast.ValueSpec:
			return p
		case ast.Expr:
		default:
			return e
		}
		e = o.parent[e]
	}
	return nil
}

// fusedAppend returns the lookup that prepareMapAppends marked in call.
func fusedAppend(call *ast.CallExpr) *ast.IndexExpr {
	if len(call.Args) == 0 {
		return nil
	}
	read, ok := ast.Unparen(call.Args[0]).(*ast.IndexExpr)
	if !ok || read.Lbrack != call.Lparen {
		return nil
	}
	return read
}

// fusedKey returns the append call if e is a variable that names the key in
// m[k] = append(m[k], ...). The compiler reads it once, after the other
// arguments, if it passes the key on as it is. Otherwise it copies the
// converted key first. open tells that it can do either.
func (o *orderer) fusedKey(e ast.Node) (_ *ast.CallExpr, open bool) {
	id, ok := e.(*ast.Ident)
	if !ok {
		return nil, false
	}
	n := o.outerParen(id)
	index, ok := o.parent[n].(*ast.IndexExpr)
	if !ok || index.Index != n {
		return nil, false
	}
	n = o.outerParen(index)
	if call, ok := o.parent[n].(*ast.CallExpr); ok {
		n = o.outerParen(call)
	}
	as, ok := o.parent[n].(*ast.AssignStmt)
	if !ok || len(as.Lhs) != 1 || len(as.Rhs) != 1 {
		return nil, false
	}
	call, ok := ast.Unparen(as.Rhs[0]).(*ast.CallExpr)
	left, ok2 := ast.Unparen(as.Lhs[0]).(*ast.IndexExpr)
	if !ok || !ok2 || fusedAppend(call) == nil || index != left && index != fusedAppend(call) {
		return nil, false
	}
	store := o.stores[left.Lbrack]
	if store == nil {
		return nil, false
	}
	if copiedKey(store) {
		return call, true
	}
	key := store.Key.Type()
	for _, kind := range []types.BasicKind{types.String, types.Uint32, types.Uint64} {
		if types.Identical(key, types.Typ[kind]) {
			return call, false
		}
	}
	return nil, false
}

// outerParen returns the outermost parentheses around e, or e.
func (o *orderer) outerParen(e ast.Node) ast.Node {
	for {
		p, ok := o.parent[e].(*ast.ParenExpr)
		if !ok {
			return e
		}
		e = p
	}
}

// within reports whether n is node or inside it.
func (o *orderer) within(n, node ast.Node) bool {
	for ; n != nil; n = o.parent[n] {
		if n == node {
			return true
		}
	}
	return false
}

// last returns the last call or receive inside scope that runs after ins
// and, unless end is nil, before end.
func (o *orderer) last(scope ast.Node, ins, end ssa.Instruction) ssa.Instruction {
	if scope == nil {
		return nil
	}
	var last ssa.Instruction
	for _, c := range o.changes {
		if o.seq[c.ins] < o.seq[ins] || c.node == scope || !o.within(c.node, scope) {
			continue
		}
		// Only one side of && and || always runs. Wait for the result.
		at := c.ins
		for n := c.node; n != scope; n = o.parent[n] {
			p, ok := o.parent[n].(*ast.BinaryExpr)
			if ok && (p.Op == token.LAND || p.Op == token.LOR) {
				at = o.phis[p]
				if at == nil {
					o.refuse(p.OpPos, "internal error: missing result of "+p.Op.String())
				}
			}
		}
		if (end == nil || o.seq[at] < o.seq[end]) && (last == nil || o.seq[at] > o.seq[last]) {
			last = at
		}
	}
	return last
}

// move makes ins wait for last, and with it everything that uses its result
// before then.
func (o *orderer) move(ins, last ssa.Instruction) {
	if to := o.to[ins]; to != nil && o.seq[to] >= o.seq[last] {
		return
	}
	switch i := ins.(type) {
	case *ssa.Lookup:
		if e, ok := o.node[i.Pos()].(*ast.CallExpr); ok && fusedAppend(e) != nil {
			return // orderMapAppends runs it right before the append
		}
	case *ssa.Store, *ssa.UnOp, *ssa.BinOp, *ssa.FieldAddr, *ssa.Field, *ssa.IndexAddr, *ssa.Index,
		*ssa.Convert, *ssa.ChangeType, *ssa.ChangeInterface, *ssa.MakeInterface, *ssa.SliceToArrayPointer,
		*ssa.TypeAssert, *ssa.MakeClosure, *ssa.Slice, *ssa.Extract:
	case *ssa.Call:
		if !pureBuiltin(&i.Call) {
			o.unordered(ins)
		}
	default:
		o.unordered(ins)
	}
	o.to[ins] = last
	for _, use := range o.dependents(ins) {
		if o.seq[use] > o.seq[ins] && o.seq[use] < o.seq[last] {
			o.move(use, last)
		}
	}
}

func (o *orderer) unordered(ins ssa.Instruction) {
	o.refuse(ins.Pos(), "internal error: "+KindName(ins)+" runs before its operands")
}

// Refusal identifies the operand whose evaluation order cannot be modeled.
type Refusal struct {
	Pos    token.Position
	Reason string
}

func (r *Refusal) Error() string {
	return fmt.Sprintf("%s:%d: %s", filepath.Base(r.Pos.Filename), r.Pos.Line, r.Reason)
}

func (o *orderer) refuse(at token.Pos, reason string) {
	pos := o.fn.Prog.Fset.Position(at)
	panic(&Refusal{Pos: pos, Reason: reason})
}

// dependents returns the instructions that need the effect of ins.
func (o *orderer) dependents(ins ssa.Instruction) []ssa.Instruction {
	if store, ok := ins.(*ssa.Store); ok {
		if lit := o.literal(store.Addr); lit != nil {
			return o.literalUses(lit)
		}
		return nil
	}
	return o.uses(ins.(ssa.Value))
}

// literalUses returns the instructions that read or pass on the storage of a
// literal, and the stores that fill it.
func (o *orderer) literalUses(x ssa.Value) []ssa.Instruction {
	var list []ssa.Instruction
	for _, use := range o.uses(x) {
		switch use := use.(type) {
		case *ssa.FieldAddr:
			list = append(list, o.literalUses(use)...)
		case *ssa.IndexAddr:
			list = append(list, o.literalUses(use)...)
		case *ssa.UnOp:
			list = append(list, use)
		}
	}
	return list
}

// moveAddresses delays the address computations that only moved
// instructions use, since they can panic too.
func (o *orderer) moveAddresses() {
	for _, ins := range slices.Backward(o.code) {
		if o.to[ins] != nil {
			continue
		}
		switch i := ins.(type) {
		case *ssa.FieldAddr, *ssa.IndexAddr:
			if o.literal(i.(ssa.Value)) != nil {
				continue
			}
		case *ssa.SliceToArrayPointer:
		default:
			continue
		}
		x := ins.(ssa.Value)
		if o.refs[x].value {
			continue
		}
		var last ssa.Instruction
		uses := o.uses(x)
		for _, use := range uses {
			to := o.to[use]
			if to == nil {
				last = nil
				break
			}
			if last == nil || o.seq[to] < o.seq[last] {
				last = to
			}
		}
		if last != nil {
			o.to[ins] = last
		}
	}
}

func (o *orderer) result() *Order {
	r := &Order{
		blocks: o.blocks,
		after:  map[ssa.Instruction][]ssa.Instruction{},
		moved:  map[ssa.Instruction]bool{},
		Copies: map[ssa.Instruction]ssa.Instruction{},
		Opened: map[ssa.Instruction]token.Pos{},
	}
	var moved []ssa.Instruction
	for _, ins := range o.code {
		if to := o.to[ins]; to != nil {
			moved = append(moved, ins)
			r.moved[ins] = true
			r.after[to] = append(r.after[to], ins)
		}
	}
	copies := map[ssa.Instruction]*earlyCopies{} // by the place of the copies
	for _, ins := range moved {
		x, ok := ins.(ssa.Value)
		if !ok || !readsOperand(ins) {
			continue
		}
		for _, place := range o.earlier(ins) {
			c := copies[place]
			if c == nil {
				c = &earlyCopies{o: o, of: map[ssa.Instruction]bool{}}
				copies[place] = c
			}
			c.add(ins)
			c.checks = append(c.checks, x)
		}
	}
	for _, place := range o.code {
		if c := copies[place]; c != nil {
			c.emit(r, place)
		}
	}
	return r
}

// readsOperand reports whether a moved instruction reads something that a
// call can change.
func readsOperand(ins ssa.Instruction) bool {
	switch i := ins.(type) {
	case *ssa.UnOp:
		return i.Op == token.MUL
	case *ssa.Lookup, *ssa.TypeAssert, *ssa.Convert:
		return true
	}
	return false
}

// earlier returns the other places where the compiler may evaluate a moved
// instruction. Each one is an instruction to run it after, or ins itself
// for the place that ins had.
func (o *orderer) earlier(ins ssa.Instruction) []ssa.Instruction {
	var places []ssa.Instruction
	add := func(place ssa.Instruction) {
		if place == nil {
			place = ins
		}
		if place != o.to[ins] && !slices.Contains(places, place) {
			places = append(places, place)
		}
	}
	e := o.operand(ins)
	scope := o.scope(e)

	// The compiler copies some operands when it builds an operation around
	// them. That happens before the later calls outside the operation.
	seen := map[ssa.Instruction]bool{}
	var follow func(ssa.Instruction)
	follow = func(at ssa.Instruction) {
		if i, ok := at.(*ssa.MakeInterface); ok && copiedOperand(i.X.Type()) {
			// go/ssa converts the arguments of a call after the last one.
			add(o.last(o.operand(i.X.(ssa.Instruction)), ins, nil))
		}
		if seen[at] || o.to[at] == nil {
			return
		}
		seen[at] = true
		copied := false
		switch i := at.(type) {
		case *ssa.Lookup:
			// Instrumented builds read the map in order.
			copied = !isText(i.X.Type())
		case *ssa.TypeAssert:
			copied = true // likewise
		case *ssa.BinOp:
			copied = copiedOperand(i.X.Type())
		}
		if copied {
			add(o.last(scope, ins, at))
		}
		for _, use := range o.dependents(at) {
			follow(use)
		}
	}
	follow(ins)

	for n := e; n != nil && n != scope; n = o.parent[n] {
		switch p := o.parent[n].(type) {
		case *ast.KeyValueExpr:
			if store := o.stores[p.Colon]; store != nil && n == p.Key && copiedKey(store) {
				add(o.last(p.Key, ins, nil))
			}
		case *ast.IndexExpr:
			if store := o.stores[p.Lbrack]; store != nil && n == p.Index && copiedKey(store) {
				add(o.last(p.Index, ins, nil))
			}
		}
	}

	if call, open := o.fusedKey(e); call != nil && open {
		add(nil)
	}

	// The compiler can turn a method call on a local interface variable into
	// a type assertion and a direct call.
	if id, ok := e.(*ast.Ident); ok && types.IsInterface(ins.(ssa.Value).Type()) {
		n := o.outerParen(id)
		if sel, ok := o.parent[n].(*ast.SelectorExpr); ok && sel.X == n {
			add(nil)
		}
	}
	return places
}

// directInterface reports whether an interface holds values of type t in its
// data word, without a pointer to them.
func directInterface(t types.Type) bool {
	switch t := t.Underlying().(type) {
	case *types.Pointer, *types.Chan, *types.Map, *types.Signature:
		return true
	case *types.Basic:
		return t.Kind() == types.UnsafePointer
	case *types.Struct:
		return t.NumFields() == 1 && directInterface(t.Field(0).Type())
	case *types.Array:
		return t.Len() == 1 && directInterface(t.Elem())
	}
	return false
}

// copiedOperand reports whether the compiler can need the address of an
// operand of type t to compare it or to convert it to an interface. It then
// copies an operand that has none.
func copiedOperand(t types.Type) bool {
	switch t.Underlying().(type) {
	case *types.Struct, *types.Array:
		return true
	}
	return hasInfo(t, types.IsComplex)
}

var gcSizes = types.SizesFor("gc", runtime.GOARCH)

// copiedKey is like copiedOperand for the key of a map assignment. Maps with
// large elements and with keys that are neither strings nor of four or
// eight bytes take the address of the key.
func copiedKey(store *ssa.MapUpdate) bool {
	m := store.Map.Type().Underlying().(*types.Map)
	const maxFastElem = 128
	if gcSizes.Sizeof(m.Elem()) > maxFastElem {
		return true
	}
	switch k := m.Key().Underlying().(type) {
	case *types.Pointer, *types.Chan:
		return false
	case *types.Basic:
		size := gcSizes.Sizeof(k)
		return k.Info()&types.IsString == 0 && (k.Info()&types.IsInteger == 0 || size != 4 && size != 8)
	}
	return true
}

// earlyCopies builds the instructions that evaluate operands early.
type earlyCopies struct {
	o      *orderer
	of     map[ssa.Instruction]bool
	checks []ssa.Value
}

// add copies ins and the moved instructions that it depends on.
func (c *earlyCopies) add(ins ssa.Instruction) {
	if c.of[ins] {
		return
	}
	c.of[ins] = true
	var buf [8]*ssa.Value
	for _, x := range ins.Operands(buf[:0]) {
		if x == nil || *x == nil {
			continue
		}
		if lit := c.o.literal(*x); lit != nil {
			c.addLiteral(lit, c.o.seq[ins])
		}
		if def, ok := (*x).(ssa.Instruction); ok && c.o.to[def] != nil {
			c.add(def)
		}
	}
}

// addLiteral copies the storage of a literal and what fills it before end.
func (c *earlyCopies) addLiteral(lit *ssa.Alloc, end int) {
	if c.of[lit] {
		return
	}
	c.of[lit] = true
	var fill func(x ssa.Value)
	fill = func(x ssa.Value) {
		for _, use := range c.o.uses(x) {
			if c.o.seq[use] >= end {
				continue
			}
			switch use := use.(type) {
			case *ssa.FieldAddr:
				c.of[use] = true
				fill(use)
			case *ssa.IndexAddr:
				c.of[use] = true
				fill(use)
			case *ssa.Store:
				if use.Addr == x {
					c.add(use)
				}
			}
		}
	}
	fill(lit)
}

// emit puts the copies after place and the checks after the originals.
func (c *earlyCopies) emit(r *Order, place ssa.Instruction) {
	made := map[ssa.Value]ssa.Value{}
	list := make([]ssa.Instruction, 0, len(c.of))
	for ins := range c.of {
		list = append(list, ins)
	}
	slices.SortFunc(list, func(a, b ssa.Instruction) int { return cmp.Compare(c.o.seq[a], c.o.seq[b]) })
	pos := c.checks[0].(ssa.Instruction).Pos()
	if e := c.o.operand(c.checks[0].(ssa.Instruction)); e != nil {
		pos = e.Pos()
	}
	for _, ins := range list {
		dup := copyInstruction(ins)
		if dup == nil {
			c.o.refuse(pos, "a later call or receive in the statement can change this operand (assign the operand to a variable first)")
		}
		var buf [8]*ssa.Value
		for _, x := range dup.Operands(buf[:0]) {
			if x != nil && made[*x] != nil {
				*x = made[*x]
			}
		}
		if x, ok := ins.(ssa.Value); ok {
			made[x] = dup.(ssa.Value)
		}
		r.Copies[dup] = ins
		r.Opened[dup] = pos
		r.after[place] = append(r.after[place], dup)
	}
	for _, x := range c.checks {
		ins := x.(ssa.Instruction)
		check := &OperandCheck{Instruction: ins, pos: ins.Pos(), Late: x, Early: made[x]}
		if e := c.o.operand(ins); e != nil {
			check.pos = e.Pos()
		}
		to := c.o.to[ins]
		r.after[to] = append(r.after[to], check)
	}
}

// copyInstruction returns a copy of ins with operands of its own, or nil if
// the model cannot run it twice.
func copyInstruction(ins ssa.Instruction) ssa.Instruction {
	switch i := ins.(type) {
	case *ssa.Alloc:
		dup := *i
		return &dup
	case *ssa.Store:
		dup := *i
		return &dup
	case *ssa.UnOp:
		dup := *i
		return &dup
	case *ssa.BinOp:
		dup := *i
		return &dup
	case *ssa.FieldAddr:
		dup := *i
		return &dup
	case *ssa.Field:
		dup := *i
		return &dup
	case *ssa.IndexAddr:
		dup := *i
		return &dup
	case *ssa.Index:
		dup := *i
		return &dup
	case *ssa.Lookup:
		dup := *i
		return &dup
	case *ssa.Convert:
		dup := *i
		return &dup
	case *ssa.ChangeType:
		dup := *i
		return &dup
	case *ssa.ChangeInterface:
		dup := *i
		return &dup
	case *ssa.MakeInterface:
		dup := *i
		return &dup
	case *ssa.SliceToArrayPointer:
		dup := *i
		return &dup
	case *ssa.TypeAssert:
		dup := *i
		return &dup
	}
	return nil
}

func hasInfo(t types.Type, info types.BasicInfo) bool {
	b, ok := t.Underlying().(*types.Basic)
	return ok && b.Info()&info != 0
}

func isText(t types.Type) bool { return hasInfo(t, types.IsString) }

// KindName names the SSA instruction kind for diagnostics.
func KindName(ins ssa.Instruction) string {
	return strings.TrimPrefix(fmt.Sprintf("%T", ins), "*ssa.")
}
