package compiler

import (
	"go/ast"
	"go/token"
	"go/types"
	"slices"

	"github.com/loov/schedtest/internal/gosource"
)

// confinement checks that a method which the plan calls as written depends
// only on the world and its arguments, and changes nothing else. The search
// copies the world for each path, so state outside it would leak from one
// path into the next. The check lists what it knows to be safe and refuses
// the rest.
type confinement struct {
	*source
	name  string // of the atomic method
	funcs map[atomicCall]bool
	types map[types.Type]bool // whether a value of the type is confined

	sprint   *types.Func // fmt.Sprint while checking a formatting callback
	dispatch []func()    // calls that depend on the dynamic types
	prints   []printCall
	held     []types.Type // of the values that code may store in an interface
	typeArgs []types.Type // of the generic functions that it calls
}

// An ordinary helper can also run inside a formatting method. A panic
// escaping it then becomes another value for fmt to print.
type atomicCall struct {
	fn       *types.Func
	printing bool
}

// pure lists the packages whose functions depend only on their arguments. A
// list of names limits a package to those functions and, with a type before
// the dot, methods.
var pure = map[string][]string{
	"bytes": nil, "cmp": nil, "container/heap": nil, "container/list": nil, "container/ring": nil, "errors": nil,
	"math": nil, "math/big": nil, "math/bits": nil, "math/cmplx": nil, "slices": nil, "sort": nil, "strconv": nil,
	"strings": nil, "unicode": nil, "unicode/utf16": nil, "unicode/utf8": nil,
	"fmt": {"Append", "Appendf", "Appendln", "Errorf", "Sprint", "Sprintf", "Sprintln"},
	// The others expose iteration order to a caller or callback.
	"maps": {"Clone", "Copy", "Equal"},
	"time": {
		"Duration.Abs", "Duration.Hours", "Duration.Microseconds", "Duration.Milliseconds", "Duration.Minutes",
		"Duration.Nanoseconds", "Duration.Round", "Duration.Seconds", "Duration.String", "Duration.Truncate", "Month.String", "Weekday.String",
	},
}

// confined checks the body of an atomic method and of every function that it
// may call. The result does not depend on the call, so one check is enough.
func (s *source) confined(method *ast.FuncDecl) {
	if s.passed[method] {
		return
	}
	c := &confinement{source: s, name: s.nativeName(s.info.Defs[method.Name].(*types.Func)), funcs: map[atomicCall]bool{}, types: map[types.Type]bool{}}
	c.function(method, s.info.Defs[method.Name].(*types.Func))
	// A callback can put another type in an interface or introduce
	// more calls. Repeat until all reachable functions are checked.
	for {
		n := len(c.funcs)
		for _, check := range c.dispatch {
			check()
		}
		if len(c.funcs) == n {
			break
		}
	}
	c.printed()
	s.passed[method] = true
}

// refuse reports what an atomic method does outside the world.
func (c *confinement) refuse(n ast.Node, what string) {
	c.fail(n, what+" in the atomic method "+c.name+"; use only its arguments and the world")
}

// later checks a call after the walk has collected dynamic types.
// Keep the formatting context of the caller for the delayed check.
func (c *confinement) later(sprint *types.Func, check func()) {
	c.dispatch = append(c.dispatch, func() {
		c.sprint = sprint
		check()
		c.sprint = nil
	})
}

// function checks fn once per calling context.
func (c *confinement) function(n ast.Node, fn *types.Func) {
	fn = fn.Origin()
	key := atomicCall{fn, c.sprint != nil}
	if c.funcs[key] {
		return
	}
	c.funcs[key] = true
	if recv := fn.Signature().Recv(); recv != nil && types.IsInterface(recv.Type()) {
		// A struct can promote the method of an embedded interface.
		c.interfaceCall(n, fn)
		return
	}
	if fn.Pkg() != c.pkg {
		c.external(n, fn)
		return
	}
	decl := c.functions[fn]
	if decl == nil || decl.Body == nil {
		c.refuse(n, "function "+fn.Name()+" without a Go body")
	}
	c.defined(decl)
	// A different build may select an unchecked implementation of a helper.
	c.useCode(decl)
	ast.PreorderStack(decl.Body, nil, c.node)
	// A call or a variable explains more than the type of its value, so
	// look at the types last.
	ast.Inspect(decl.Body, func(n ast.Node) bool {
		if x, ok := n.(ast.Expr); ok {
			tv := c.info.Types[x]
			if tv.IsValue() {
				c.value(x, tv.Type)
			}
			return tv.Value == nil
		}
		return true
	})
}

// node checks n without its children and reports whether to visit them.
func (c *confinement) node(n ast.Node, stack []ast.Node) bool {
	if x, ok := n.(ast.Expr); ok {
		c.hold(x, stack)
		if c.info.Types[x].Value != nil {
			return false
		}
	}
	switch n := n.(type) {
	case *ast.Ident:
		c.ident(n, stack)
	case *ast.CallExpr:
		fn, _ := callee(c.info, n.Fun)
		if c.sprint != nil && c.builtin(n, "panic") {
			// fmt catches a panicking method and prints its payload
			// with %v. Check that argument like an operand of Sprint.
			fn = c.sprint
		}
		if fn != nil && fn.Pkg() != nil && fn.Pkg() != c.pkg {
			id := calleeName(c.info, n.Fun)
			sprint := c.sprint
			if fn.Pkg().Path() == "fmt" {
				c.prints = append(c.prints, c.printCall(n, fn, id))
				sprint = fn.Pkg().Scope().Lookup("Sprint").(*types.Func)
			}
			c.later(sprint, func() {
				for _, m := range c.callbackMethods(n, fn, id, c) {
					c.function(n, m)
				}
			})
		}
	case *ast.UnaryExpr:
		if n.Op == token.ARROW {
			c.refuse(n, "channel receive")
		}
	case *ast.RangeStmt:
		if t := c.info.TypeOf(n.X); t != nil && gosource.SomeTerm(t, func(t types.Type) bool {
			_, ok := t.(*types.Map)
			return ok
		}) {
			c.refuse(n, "map iteration in random order")
		}
	case *ast.AssignStmt, *ast.BlockStmt, *ast.BranchStmt, *ast.CaseClause, *ast.DeclStmt, *ast.DeferStmt, *ast.EmptyStmt,
		*ast.ExprStmt, *ast.ForStmt, *ast.IfStmt, *ast.IncDecStmt, *ast.LabeledStmt, *ast.ReturnStmt, *ast.SwitchStmt, *ast.TypeSwitchStmt,
		*ast.GenDecl, *ast.TypeSpec, *ast.ValueSpec, *ast.Comment, *ast.CommentGroup,
		*ast.BasicLit, *ast.BinaryExpr, *ast.CompositeLit, *ast.FuncLit, *ast.IndexExpr, *ast.IndexListExpr, *ast.KeyValueExpr,
		*ast.ParenExpr, *ast.SelectorExpr, *ast.SliceExpr, *ast.StarExpr, *ast.TypeAssertExpr,
		*ast.ArrayType, *ast.Ellipsis, *ast.Field, *ast.FieldList, *ast.FuncType, *ast.InterfaceType, *ast.MapType, *ast.StructType:
	case *ast.GoStmt:
		c.refuse(n, "go statement")
	case *ast.SendStmt, *ast.SelectStmt, *ast.ChanType:
		c.refuse(n, "channel operation")
	default:
		c.refuse(n, "unsupported syntax")
	}
	return true
}

// ident checks the declaration that id refers to.
func (c *confinement) ident(id *ast.Ident, stack []ast.Node) {
	for t := range c.info.Instances[id].TypeArgs.Types() {
		c.value(id, t)
		c.typeArgs = append(c.typeArgs, t)
	}
	switch obj := c.info.Uses[id].(type) {
	case *types.Var:
		if obj.IsField() || obj.Pkg() == nil || obj.Parent() != obj.Pkg().Scope() {
			return
		}
		if names, ok := pure[obj.Pkg().Path()]; ok && names == nil && obj.Pkg() != c.pkg {
			var x ast.Expr = id
			if sel, ok := stack[len(stack)-1].(*ast.SelectorExpr); ok && sel.Sel == id {
				x, stack = sel, stack[:len(stack)-1]
			}
			if c.reads(x, stack) {
				return // such as strconv.ErrRange
			}
		}
		c.refuse(id, "package variable "+obj.Name())
	case *types.Func:
		recv := obj.Signature().Recv()
		if recv != nil && types.IsInterface(recv.Type()) {
			c.interfaceCall(id, obj)
			return
		}
		if obj.Pkg() == c.pkg {
			c.function(id, obj)
			return
		}
		name := c.external(id, obj)
		// maps.Equal can return false before reaching a comparison
		// that panics. Check V at the instantiation, even if the
		// function is passed on as a value.
		if obj.Pkg().Path() == "maps" && name == "Equal" {
			args := c.info.Instances[id].TypeArgs
			if args.Len() != 4 || !safeMapOperand(args.At(3), false) {
				c.refuse(id, "maps.Equal element comparison can panic in random map order")
			}
		}
		// Only a direct call shows whose methods the function calls.
		if called(id, stack) == nil && takesInterface(obj.Signature()) {
			c.refuse(id, obj.Pkg().Name()+"."+name+" used as a value")
		}
	case *types.Builtin:
		switch obj.Name() {
		case "append", "cap", "clear", "complex", "copy", "delete", "imag", "len", "make", "max", "min", "new", "panic", "real", "recover":
		default:
			c.refuse(id, "call of "+obj.Name())
		}
	}
}

// interfaceCall follows local implementations and any imported method
// that the call can reach through an interface or a type parameter.
func (c *confinement) interfaceCall(at ast.Node, fn *types.Func) {
	c.later(c.sprint, func() {
		iface := fn.Signature().Recv().Type().Underlying().(*types.Interface)
		c.dynamic(iface, func(t types.Type) {
			m := types.NewMethodSet(t).Lookup(fn.Pkg(), fn.Name())
			if m != nil {
				c.function(at, m.Obj().(*types.Func))
			}
		})
	})
}

// dynamic visits the concrete types seen in checked code that can
// implement iface, including those declared outside the package.
func (c *confinement) dynamic(iface *types.Interface, visit func(types.Type)) {
	for _, list := range [][]types.Type{c.held, c.typeArgs} {
		for _, t := range list {
			if !types.IsInterface(t) && implements(types.NewMethodSet(t), iface) {
				visit(t)
			}
		}
	}
}

// external checks the same list for direct calls, interface dispatch
// and callbacks such as the String method invoked by fmt.Sprint.
func (c *confinement) external(n ast.Node, fn *types.Func) string {
	name := fn.Name()
	if recv := fn.Signature().Recv(); recv != nil {
		if named, ok := types.Unalias(pointee(recv.Type())).(*types.Named); ok {
			name = named.Obj().Name() + "." + name
		}
	}
	if names, ok := pure[fn.Pkg().Path()]; !ok || names != nil && !slices.Contains(names, name) {
		c.refuse(n, "call of "+fn.Pkg().Name()+"."+name)
	}
	return name
}

// safeMapOperand checks that equality cannot panic, even in a field.
// For printing we also need the key order to distinguish every entry:
// NaNs can tie and pointers are ordered by allocation address.
func safeMapOperand(t types.Type, ordered bool) bool {
	switch u := t.Underlying().(type) {
	case *types.Basic:
		return !ordered || u.Info()&(types.IsBoolean|types.IsInteger|types.IsString) != 0
	case *types.Pointer, *types.Chan:
		return !ordered
	case *types.Array:
		return u.Len() == 0 || safeMapOperand(u.Elem(), ordered)
	case *types.Struct:
		for f := range u.Fields() {
			if f.Name() != "_" && !safeMapOperand(f.Type(), ordered) {
				return false
			}
		}
		return true
	}
	return false
}

// reads reports whether the code around x, which has the given ancestors,
// only reads from it. A copy that still leads to the data of x could change
// that data later, so the code has to end up with plain values or pass x to
// a function that is known to read only.
func (c *confinement) reads(x ast.Expr, stack []ast.Node) bool {
	for {
		x, stack = outerParens(x, stack)
		switch parent := stack[len(stack)-1].(type) {
		case *ast.SelectorExpr:
			if s := c.info.Selections[parent]; s != nil && s.Kind() != types.FieldVal {
				if s.Obj().Pkg() != nil && s.Obj().Pkg().Path() == "unicode" {
					return true
				}
				return types.IsInterface(c.info.TypeOf(x)) && plainData(c.info.TypeOf(x))
			}
			x, stack = parent, stack[:len(stack)-1]
			continue
		case *ast.IndexExpr:
			if parent.X == x {
				x, stack = parent, stack[:len(stack)-1]
				continue
			}
		case *ast.StarExpr:
			x, stack = parent, stack[:len(stack)-1]
			continue
		case *ast.SliceExpr:
			if parent.X == x {
				return false
			}
		case *ast.IncDecStmt:
			return false
		case *ast.RangeStmt:
			if parent.X == x {
				key, elem := c.info.TypeOf(parent.Key), c.info.TypeOf(parent.Value)
				return (parent.Key == nil || plainData(key)) && (parent.Value == nil || plainData(elem))
			}
		case *ast.CallExpr:
			if c.builtin(parent, "len") || c.builtin(parent, "cap") {
				return true
			}
			// These packages only read the tables that they take.
			if fn, ok := callee(c.info, parent.Fun); ok && fn.Pkg() != nil {
				switch fn.Pkg().Path() {
				case "unicode":
					return true
				case "bytes", "strings":
					named, ok := types.Unalias(pointee(c.info.TypeOf(x))).(*types.Named)
					if ok && named.Obj().Pkg() != nil && named.Obj().Pkg().Path() == "unicode" {
						return true
					}
				}
			}
		}
		how, _, _ := useOf(x, stack)
		return how == read && plainData(c.info.TypeOf(x))
	}
}

// plainData reports whether a copy of a value of type t shares no memory that
// code can change. The errors of the packages in pure have no fields that
// other packages can get to.
func plainData(t types.Type) bool {
	if t == nil {
		return false
	}
	if types.Identical(t, types.Universe.Lookup("error").Type()) {
		return true
	}
	switch u := t.Underlying().(type) {
	case *types.Basic:
		return u.Kind() != types.UnsafePointer
	case *types.Array:
		return plainData(u.Elem())
	case *types.Struct:
		for f := range u.Fields() {
			if !plainData(f.Type()) {
				return false
			}
		}
		return true
	}
	return false
}

// takesInterface reports whether a parameter of sig has an interface type.
func takesInterface(sig *types.Signature) bool {
	for v := range sig.Params().Variables() {
		t := v.Type()
		if slice, ok := t.Underlying().(*types.Slice); ok {
			t = slice.Elem()
		}
		if _, param := types.Unalias(t).(*types.TypeParam); !param && types.IsInterface(t) {
			return true
		}
	}
	return false
}

// value checks that a value of type t cannot reach state outside the world.
func (c *confinement) value(n ast.Node, t types.Type) {
	if !c.confinedType(t) {
		c.refuse(n, "value of type "+types.TypeString(t, types.RelativeTo(c.pkg)))
	}
}

// confinedType reports whether a new value of type t holds no channel, no
// lock and nothing else that belongs to a package outside the list. A type
// parameter stands for its arguments, which ident checks.
func (c *confinement) confinedType(t types.Type) bool {
	t = types.Unalias(t)
	if ok, seen := c.types[t]; seen {
		return ok
	}
	c.types[t] = true // until a field says otherwise
	ok := func() bool {
		// An alias can supply the type arguments of a generic receiver
		// without an instantiation appearing in the method body.
		if named, ok := t.(*types.Named); ok {
			for arg := range named.TypeArgs().Types() {
				c.typeArgs = append(c.typeArgs, arg)
				if !c.confinedType(arg) {
					return false
				}
			}
		}
		// Checked code makes every function and every value that an
		// interface holds.
		switch u := t.Underlying().(type) {
		case *types.Basic:
			return u.Kind() != types.UnsafePointer
		case *types.Interface, *types.Signature:
			return true
		}
		if named, ok := t.(*types.Named); ok && named.Obj().Pkg() != nil && named.Obj().Pkg() != c.pkg {
			names, listed := pure[named.Obj().Pkg().Path()]
			return listed && names == nil || sharedType(t)
		}
		switch u := t.Underlying().(type) {
		case *types.Pointer:
			return c.confinedType(u.Elem())
		case *types.Slice:
			return c.confinedType(u.Elem())
		case *types.Array:
			return c.confinedType(u.Elem())
		case *types.Map:
			return c.confinedType(u.Key()) && c.confinedType(u.Elem())
		case *types.Struct:
			for f := range u.Fields() {
				if !c.confinedType(f.Type()) {
					return false
				}
			}
			return true
		case *types.Tuple:
			for v := range u.Variables() {
				if !c.confinedType(v.Type()) {
					return false
				}
			}
			return true
		}
		return false
	}()
	c.types[t] = ok
	return ok
}
