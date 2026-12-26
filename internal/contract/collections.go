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
	growOp
	clipOp
	cloneOp
	concatOp
	collectOp
	collectMapOp
	mutateOp
	mutateFuncOp
	predicateOp
	selectOp
	compareOp
	searchOp
	mapDeleteOp
	insertOp
	deleteOp
	replaceOp
	appendSeqOp
	copyMapOp
	insertMapOp
	keysOp
	valuesOp
	pairsOp
	indexedOp
	chunksOp
	partsOp
	pullOp
)

func (op collectionOp) collects() bool { return op == collectOp || op == collectMapOp }

func (op collectionOp) inserts() bool {
	switch op {
	case insertOp, replaceOp, appendSeqOp, copyMapOp, insertMapOp:
		return true
	}
	return false
}

func (op collectionOp) transfers() bool { return op.inserts() || op.collects() || op == pullOp }
func (op collectionOp) writes() bool {
	return op == deleteOp || op == mutateOp || op == mutateFuncOp || op == mapDeleteOp || op.inserts()
}

func (op collectionOp) callback() bool {
	switch op {
	case mutateFuncOp, predicateOp, selectOp, compareOp, searchOp, mapDeleteOp:
		return true
	}
	return false
}

// invokes reports which arguments a collection operation calls.
// Functions held in ordinary elements are data until explicitly called.
func (op collectionOp) invokes(i, n int) bool {
	switch {
	case op.callback():
		return i == n-1
	case op.collects():
		return true // the iterator and any comparator
	case op == insertMapOp || op == appendSeqOp:
		return i == 1
	case op == mutateOp:
		return i == 1 // sort.Slice and sort.SliceStable
	case op == partsOp:
		return i == 1 // bytes.FieldsFuncSeq, whose iterator calls it
	}
	return false
}

func (op collectionOp) iterator() bool {
	switch op {
	case valuesOp, keysOp, pairsOp, indexedOp, chunksOp, partsOp:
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
	case "bytes":
		switch types.Object(fn) {
		case lookup("Lines"), lookup("SplitSeq"), lookup("SplitAfterSeq"), lookup("FieldsSeq"), lookup("FieldsFuncSeq"):
			return partsOp
		}
	case "iter":
		switch types.Object(fn) {
		case lookup("Pull"), lookup("Pull2"):
			return pullOp
		}
	case "slices":
		switch types.Object(fn) {
		case lookup("Concat"):
			return concatOp
		case lookup("Sorted"), lookup("SortedFunc"), lookup("SortedStableFunc"), lookup("Collect"):
			return collectOp
		case lookup("Clip"):
			return clipOp
		case lookup("Grow"):
			return growOp
		case lookup("Clone"), lookup("Repeat"):
			return cloneOp
		case lookup("Sort"), lookup("Reverse"), lookup("Compact"):
			return mutateOp
		case lookup("SortFunc"), lookup("SortStableFunc"), lookup("CompactFunc"), lookup("DeleteFunc"):
			return mutateFuncOp
		case lookup("ContainsFunc"), lookup("IndexFunc"), lookup("IsSortedFunc"):
			return predicateOp
		case lookup("MinFunc"), lookup("MaxFunc"):
			return selectOp
		case lookup("EqualFunc"), lookup("CompareFunc"):
			return compareOp
		case lookup("BinarySearchFunc"):
			return searchOp
		case lookup("Delete"):
			return deleteOp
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
		case lookup("DeleteFunc"):
			return mapDeleteOp
		case lookup("EqualFunc"):
			return compareOp
		case lookup("Grow"):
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

// sorts reports whether fn works on a sort.Interface. Its methods can
// change more than the elements of the operand itself.
func sorts(fn *types.Func) bool {
	if collection(fn) != mutateOp || fn.Pkg().Path() != "sort" {
		return false
	}
	lookup := fn.Pkg().Scope().Lookup
	return fn == lookup("Sort") || fn == lookup("Stable")
}

func (c *Rewriter) collectionTarget(target ast.Expr) collectionOp {
	return collection(typeutil.StaticCallee(c.info, &ast.CallExpr{Fun: target}))
}

func (c *Rewriter) writesDestination(call *ast.CallExpr, op collectionOp) bool {
	// An empty edit still returns a view into its destination.
	args := call.Args
	switch op {
	case deleteOp, replaceOp:
		if len(args) < 3 || !c.sameBound(args[1], args[2]) {
			return true
		}
		args = args[1:]
		fallthrough
	case insertOp:
		if len(args) == 2 || call.Ellipsis.IsValid() && c.emptySlice(args[len(args)-1]) {
			return false
		}
	}
	return op.writes() && !c.allocatesOnWrite(call, op)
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
		return c.writesDestination(call, collection(fn))
	}
	writes := false
	c.sources(call.Fun, true, func(target ast.Expr, _ int) {
		if c.writesDestination(call, c.collectionTarget(target)) {
			writes = true
		}
	})
	return writes
}

// A callback may be aliased or returned by a helper. Resolve its actual
// parameters as for an explicit call, binding only the position supplied.
func (c *Rewriter) bindCallback(fn binding, i int, arg binding, pending *bindings) bool {
	var args [2]binding
	args[i] = arg
	changed := false
	c.sourceValues(fn, true, func(target ast.Expr, _ int) {
		if yield := pending.yields[target]; yield != nil {
			if yield(i, arg) {
				changed = true
			}
		} else if c.bindArgs(target, args[:i+1], false) {
			changed = true
		}
	})
	return changed
}

func (c *Rewriter) bindCollectionCallback(call *ast.CallExpr, op collectionOp, pending *bindings) bool {
	args := c.assigned(call.Args)
	fn := args[len(args)-1]
	sig, ok := c.bindingType(fn).Underlying().(*types.Signature)
	if !ok {
		return false // untyped nil
	}
	params := sig.Params()
	if params.Len() > 2 {
		return false // no modeled collection calls a callback of this arity
	}
	changed := false
	for i := range params.Len() {
		if c.bindCallback(fn, i, c.callbackArg(op, sig, args, i), pending) {
			changed = true
		}
	}
	return changed
}

// callbackArg returns what a collection operation passes to parameter i of
// its callback, or an empty binding for a callback of another shape.
func (c *Rewriter) callbackArg(op collectionOp, sig *types.Signature, args []binding, i int) binding {
	if i > 1 {
		return binding{}
	}
	src := args[0]
	if i == 1 && (op == compareOp || op == searchOp) {
		src = args[1]
	}
	if i != 1 || op != searchOp {
		src.mapKey = op == mapDeleteOp && i == 0
		container := literalContainer(c.bindingType(src))
		src.element = sig.Params().At(i).Type()
		if m, ok := container.(*types.Map); src.mapKey && ok {
			src.element = m.Key()
		} else if container != nil {
			src.element = container.Elem()
		}
	}
	return src
}

// A library iterator passes its input's keys or elements to the
// implicit yield. Use its instantiated signature for the element type.
func (c *Rewriter) bindIterator(seq *ast.CallExpr, emit yieldBinding) bool {
	arg := seq.Args[0]
	sig, ok := c.info.TypeOf(seq).Underlying().(*types.Signature)
	if !ok {
		return false // the functions that iter.Pull returns
	}
	yield := sig.Params().At(0).Type().Underlying().(*types.Signature).Params()
	changed := false
	c.sources(seq.Fun, true, func(target ast.Expr, _ int) {
		bind := func(i int, b binding) {
			if emit(i, b) {
				changed = true
			}
		}
		switch c.collectionTarget(target) {
		case chunksOp, partsOp:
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

// pulledValue is a value that the next function of iter.Pull returns as
// result index.
type pulledValue struct {
	index int
	value binding
}

// transfer records references copied into a collection. A slice operation
// may write through its destination or return a new backing array.
func (c *Rewriter) transfer(call *ast.CallExpr, op collectionOp, pending *bindings) bool {
	args := c.assigned(call.Args)
	if op == pullOp {
		if c.pulled == nil {
			c.pulled = map[*ast.CallExpr][]pulledValue{}
		}
		if _, known := c.pulled[call]; known {
			return false
		}
		c.pulled[call] = nil
		pending.iterate(args[0], func(i int, b binding) bool {
			v := pulledValue{i, b}
			if slices.Contains(c.pulled[call], v) {
				return false
			}
			c.pulled[call] = append(c.pulled[call], v)
			return true
		})
		return true
	}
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
		changed := false
		if op == collectOp && len(args) == 2 { // SortedFunc and SortedStableFunc
			for i := range 2 {
				if c.bindCallback(args[1], i, b, pending) {
					changed = true
				}
			}
		}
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
			return changed
		}
		if c.writesDestination(call, op) && c.bindStore(store{dst, b, key}) {
			changed = true
		}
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
