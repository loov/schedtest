package contract

import (
	"go/ast"
	"go/types"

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
	mutateOp
	keysOp
	valuesOp
	pairsOp
	indexedOp
	chunksOp
)

func collection(fn *types.Func) collectionOp {
	if fn == nil || fn.Pkg() == nil || fn.Signature().Recv() != nil {
		return otherOp
	}
	lookup := fn.Pkg().Scope().Lookup
	switch fn.Pkg().Path() {
	case "slices":
		switch types.Object(fn) {
		case lookup("Clip"):
			return clipOp
		case lookup("Grow"):
			return viewOp
		case lookup("Clone"), lookup("Repeat"):
			return cloneOp
		case lookup("Sort"), lookup("SortFunc"), lookup("SortStableFunc"), lookup("Reverse"),
			lookup("Compact"), lookup("CompactFunc"), lookup("Delete"), lookup("DeleteFunc"),
			lookup("Insert"), lookup("Replace"), lookup("AppendSeq"):
			return mutateOp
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
		case lookup("Copy"), lookup("Insert"), lookup("DeleteFunc"), lookup("Grow"):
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
		return collection(fn) == mutateOp
	}
	writes := false
	c.sources(call.Fun, true, func(target ast.Expr, _ int) {
		if c.collectionTarget(target) == mutateOp {
			writes = true
		}
	})
	return writes
}

// A library iterator passes its input's keys or elements to the
// implicit yield. Use its instantiated signature for the element type.
func (c *Rewriter) bindIterator(loop *ast.RangeStmt, seq *ast.CallExpr, pending *bindings) bool {
	arg := seq.Args[0]
	param := c.info.TypeOf(seq).Underlying().(*types.Signature).Params().At(0)
	yield := param.Type().Underlying().(*types.Signature).Params()
	changed := false
	c.sources(seq.Fun, true, func(target ast.Expr, _ int) {
		bind := func(x ast.Expr, b binding) {
			if c.assign([]ast.Expr{x}, []binding{b}, pending) {
				changed = true
			}
		}
		switch c.collectionTarget(target) {
		case chunksOp:
			bind(loop.Key, single(arg))
		case valuesOp:
			bind(loop.Key, binding{x: arg, element: yield.At(0).Type()})
		case keysOp:
			bind(loop.Key, binding{x: arg, element: yield.At(0).Type(), mapKey: true})
		case pairsOp:
			bind(loop.Key, binding{x: arg, element: yield.At(0).Type(), mapKey: true})
			fallthrough
		case indexedOp:
			bind(loop.Value, binding{x: arg, element: yield.At(1).Type()})
		}
	})
	return changed
}
