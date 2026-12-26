package contract

import (
	"go/ast"
	"go/types"
	"slices"

	"golang.org/x/tools/go/types/typeutil"
)

// collectionOp describes how a standard library function uses its first
// argument when the body is outside the package under analysis.
type collectionOp uint8

const (
	otherOp collectionOp = iota
	viewOp
	clipOp
	cloneOp
	concatOp
	collectOp
	collectMapOp
	mutateOp
	insertOp
	replaceOp
	appendSeqOp
	copyMapOp
	insertMapOp
	keysOp
	valuesOp
	pairsOp
	indexedOp
	chunksOp
)

func (op collectionOp) collects() bool { return op == collectOp || op == collectMapOp }

func (op collectionOp) inserts() bool {
	switch op {
	case insertOp, replaceOp, appendSeqOp, copyMapOp, insertMapOp:
		return true
	}
	return false
}

func (op collectionOp) transfers() bool { return op.inserts() || op.collects() }
func (op collectionOp) writes() bool    { return op == mutateOp || op.inserts() }

func (op collectionOp) iterator() bool {
	switch op {
	case valuesOp, keysOp, pairsOp, indexedOp, chunksOp:
		return true
	}
	return false
}

func collection(fn *types.Func) collectionOp {
	if fn == nil || fn.Pkg() == nil || fn.Signature().Recv() != nil {
		return otherOp
	}
	lookup := fn.Pkg().Scope().Lookup
	switch fn.Pkg().Path() {
	case "slices":
		switch types.Object(fn) {
		case lookup("Concat"):
			return concatOp
		case lookup("Sorted"), lookup("SortedFunc"), lookup("SortedStableFunc"), lookup("Collect"):
			return collectOp
		case lookup("Clip"):
			return clipOp
		case lookup("Grow"):
			return viewOp
		case lookup("Clone"), lookup("Repeat"):
			return cloneOp
		case lookup("Sort"), lookup("SortFunc"), lookup("SortStableFunc"), lookup("Reverse"),
			lookup("Compact"), lookup("CompactFunc"), lookup("Delete"), lookup("DeleteFunc"):
			return mutateOp
		case lookup("Insert"):
			return insertOp
		case lookup("Replace"):
			return replaceOp
		case lookup("AppendSeq"):
			return appendSeqOp
		case lookup("Values"):
			return valuesOp
		case lookup("All"), lookup("Backward"):
			return indexedOp
		case lookup("Chunk"):
			return chunksOp
		}
	case "maps":
		switch types.Object(fn) {
		case lookup("Clone"):
			return cloneOp
		case lookup("Collect"):
			return collectMapOp
		case lookup("Copy"):
			return copyMapOp
		case lookup("Insert"):
			return insertMapOp
		case lookup("DeleteFunc"), lookup("Grow"):
			return mutateOp
		case lookup("Keys"):
			return keysOp
		case lookup("Values"):
			return valuesOp
		case lookup("All"):
			return pairsOp
		}
	case "sort":
		switch types.Object(fn) {
		case lookup("Ints"), lookup("Strings"), lookup("Float64s"), lookup("Slice"), lookup("SliceStable"), lookup("Sort"), lookup("Stable"):
			return mutateOp
		}
	}
	return otherOp
}

func (c *Rewriter) collectionTarget(target ast.Expr) collectionOp {
	return collection(typeutil.StaticCallee(c.info, &ast.CallExpr{Fun: target}))
}

func (c *Rewriter) writesElements(call *ast.CallExpr) bool {
	if len(call.Args) == 0 || c.info.Types[call.Fun].IsType() {
		return false
	}
	switch fn := typeutil.Callee(c.info, call).(type) {
	case *types.Builtin:
		switch fn {
		case types.Universe.Lookup("clear"):
			return !c.emptySlice(call.Args[0])
		case types.Universe.Lookup("delete"):
			return true
		}
		return c.sliceStore(call)
	case *types.Func:
		return collection(fn).writes()
	}
	writes := false
	c.sources(call.Fun, true, func(target ast.Expr, _ int) {
		if c.collectionTarget(target).writes() {
			writes = true
		}
	})
	return writes
}

// A library iterator passes its input's keys or elements to the
// implicit yield. Use its instantiated signature for the element type.
func (c *Rewriter) bindIterator(seq *ast.CallExpr, emit yieldBinding) bool {
	arg := seq.Args[0]
	param := c.info.TypeOf(seq).Underlying().(*types.Signature).Params().At(0)
	yield := param.Type().Underlying().(*types.Signature).Params()
	changed := false
	c.sources(seq.Fun, true, func(target ast.Expr, _ int) {
		bind := func(i int, b binding) {
			if emit(i, b) {
				changed = true
			}
		}
		switch c.collectionTarget(target) {
		case chunksOp:
			bind(0, single(arg))
		case valuesOp:
			bind(0, binding{x: arg, element: yield.At(0).Type()})
		case keysOp:
			bind(0, binding{x: arg, element: yield.At(0).Type(), mapKey: true})
		case pairsOp:
			bind(0, binding{x: arg, element: yield.At(0).Type(), mapKey: true})
			fallthrough
		case indexedOp:
			bind(1, binding{x: arg, element: yield.At(1).Type()})
		}
	})
	return changed
}

// transfer records references copied into a collection. A slice operation
// may write through its destination or return a new backing array.
func (c *Rewriter) transfer(call *ast.CallExpr, op collectionOp, pending *bindings) bool {
	args := c.assigned(call.Args)
	if len(args) < 2 && !op.collects() {
		return false
	}
	dst := &ast.IndexExpr{X: args[0].x}
	isMap := op == copyMapOp || op == insertMapOp || op == collectMapOp
	dstType := c.bindingType(args[0])
	if !isMap || op.collects() {
		result := c.info.TypeOf(call)
		if !op.collects() {
			c.views.copied(result, dstType)
		}
		dstType = result
	}
	bind := func(i int, b binding) bool {
		key := isMap && i == 0
		src := c.bindingType(b)
		if u, ok := dstType.Underlying().(elementType); ok {
			to := u.Elem()
			if m, ok := u.(*types.Map); key && ok {
				to = m.Key()
			}
			c.views.copied(to, src)
		}
		if src != nil && !storedReference(src) {
			return false
		}
		changed := op.writes() && c.bindStore(store{dst, b, key})
		if !isMap || op.collects() {
			pos := call.Lparen
			e := element{1, b, key}
			if !slices.Contains(c.elements[pos], e) {
				c.elements[pos] = append(c.elements[pos], e)
				changed = true
			}
		}
		return changed
	}
	switch op {
	case insertMapOp, appendSeqOp, collectMapOp, collectOp:
		if pending.sequences[call] {
			return false
		}
		if pending.sequences == nil {
			pending.sequences = make(map[*ast.CallExpr]bool)
		}
		pending.sequences[call] = true
		seq := 1
		if op.collects() {
			seq = 0
		}
		pending.iterate(args[seq], bind)
		return true
	case copyMapOp:
		src := args[1]
		t := c.bindingType(src)
		key, elem := t, t
		if m, ok := t.Underlying().(*types.Map); ok {
			key, elem = m.Key(), m.Elem()
		}
		src.mapKey, src.element = true, key
		changed := bind(0, src)
		src.mapKey, src.element = false, elem
		return bind(1, src) || changed
	}
	start := 2
	if op == replaceOp {
		start++
	}
	changed := false
	for i, src := range args {
		if i < start {
			continue
		}
		if call.Ellipsis.IsValid() {
			src.element = c.bindingType(src)
			if s, ok := src.element.Underlying().(*types.Slice); ok {
				src.element = s.Elem()
			}
		}
		if bind(0, src) {
			changed = true
		}
	}
	return changed
}
