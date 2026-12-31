package native

import (
	"go/ast"
	"go/types"
	"slices"
	"strings"

	"github.com/loov/schedtest/internal/gosource"
)

// assertion is a method that a package looks for in the dynamic type of a
// value, beyond the methods of the interface that it takes the value as.
type assertion struct {
	name            string
	params, results int
}

type packageAssertions struct {
	methods []assertion
	prints  bool
}

// asserts describes the packages whose source shows which methods they look
// for. Those with prints also visit the exported fields and the elements of a
// value. A package that is not here may look for any method, and use
// reflection on everything that a value leads to.
var asserts = func() map[string]packageAssertions {
	printed := []assertion{{"Format", 2, 0}, {"String", 0, 1}, {"GoString", 0, 1}, {"Error", 0, 1}}
	writers := []assertion{{"ReadFrom", 1, 2}, {"WriteTo", 1, 2}, {"WriteString", 1, 2}}
	list := map[string]packageAssertions{
		"fmt":           {append(printed, assertion{"Scan", 2, 1}, assertion{"ReadRune", 0, 3}, assertion{"UnreadRune", 0, 1}), true},
		"log":           {printed, true},
		"testing":       {printed, true},
		"encoding/json": {}, // see jsonMethods for the values that it encodes
		"errors":        {[]assertion{{"Is", 1, 1}, {"As", 1, 1}, {"Unwrap", 0, 1}}, false},
		"io":            {writers, false},
		"bufio":         {writers, false},
		"strings":       {writers, false},
		"context":       {[]assertion{{"AfterFunc", 1, 1}, {"String", 0, 1}}, false},
	}
	for _, path := range []string{"", "/internal/search", "/native", "/machine", "/linear", "/protocol", "/transport"} {
		list["github.com/loov/schedtest"+path] = packageAssertions{printed, true}
	}
	for _, path := range []string{
		"bytes", "cmp", "container/heap", "container/list", "container/ring", "iter", "maps", "math", "math/bits",
		"reflect", "runtime", "slices", "sort", "strconv", "sync", "sync/atomic", "time", "unicode", "unicode/utf8", "unique",
	} {
		list[path] = packageAssertions{}
	}
	return list
}()

// foreignArg is a value that code of another package receives.
type foreignArg struct {
	iface *types.Interface // nil for a callback of known signature
	typ   types.Type
}

type foreignTargets struct {
	methods   []*types.Func
	callbacks []types.Type
	opaque    bool // an interface may hold callbacks of any signature
}

// foreignCalls collects the local methods and callbacks that fn can
// invoke through its arguments. id names fn and holds its type arguments.
func (s *source) foreignCalls(call *ast.CallExpr, fn *types.Func, id *ast.Ident, targets *foreignTargets) {
	if fn.Pkg() == nil || fn.Pkg() == s.pkg {
		return
	}
	known, listed := asserts[fn.Pkg().Path()]
	plain := false // the function prints each value with the verb %v
	switch fn.Pkg().Path() {
	case "fmt", "log", "testing":
		plain = !strings.HasSuffix(fn.Name(), "f")
	}
	args := s.foreignArgs(call, fn, id)
	if recv := fn.Signature().Recv(); !listed && recv != nil {
		args = append(args, elementArgs(recv.Type(), map[types.Type]bool{})...)
	}
	for _, arg := range args {
		if arg.iface == nil {
			if !listed {
				targets.callbacks = append(targets.callbacks, arg.typ)
			}
			continue
		}
		wanted := func(m *types.Func) bool {
			for want := range arg.iface.Methods() {
				if m.Id() == want.Id() && gosource.MayMatchMethod(m.Signature(), want.Signature()) {
					return true
				}
			}
			if !listed {
				return m.Exported()
			}
			sig := m.Signature()
			return slices.Contains(known.methods, assertion{m.Name(), sig.Params().Len(), sig.Results().Len()})
		}
		add := func(m *types.Func) {
			if m = m.Origin(); m.Pkg() == s.pkg && wanted(m) && !slices.Contains(targets.methods, m) {
				targets.methods = append(targets.methods, m)
			}
		}
		if fn.Pkg().Path() == "encoding/json" && arg.iface.Empty() {
			// The others are readers and writers.
			s.jsonMethods(fn, arg.typ, func(m *types.Func) {
				if m = m.Origin(); m.Pkg() == s.pkg && !slices.Contains(targets.methods, m) {
					targets.methods = append(targets.methods, m)
				}
			})
			continue
		}
		seen, opened := map[types.Type]bool{}, map[*types.Interface]bool{}
		var visit func(t types.Type, top bool)
		// anyOf visits every type that a value of interface type t can
		// hold.
		anyOf := func(t *types.Interface) {
			if opened[t] {
				return
			}
			opened[t] = true
			if !listed {
				// A foreign struct hidden by an interface can hold
				// a callback in a field that we cannot see.
				targets.opaque = true
			}
			for _, held := range s.holds(t) {
				visit(types.NewPointer(held), true)
				if implements(types.NewMethodSet(held), t) {
					visit(held, true)
				}
			}
		}
		visit = func(t types.Type, top bool) {
			if t = types.Unalias(t); seen[t] {
				return
			}
			seen[t] = true
			if iface, ok := t.Underlying().(*types.Interface); ok {
				anyOf(iface)
				return
			}
			methods := types.NewMethodSet(t)
			if _, ok := t.Underlying().(*types.Pointer); !ok && !listed {
				// Reflection can copy a value to get its address.
				methods = types.NewMethodSet(types.NewPointer(t))
			}
			for m := range methods.Methods() {
				add(m.Obj().(*types.Func))
			}
			if fn.Pkg().Path() == "errors" && methods.Lookup(nil, "Unwrap") != nil {
				// The chain can hold any other error.
				anyOf(types.Universe.Lookup("error").Type().Underlying().(*types.Interface))
			}
			if listed && !known.prints || plain && printsItself(methods) {
				return
			}
			switch u := t.Underlying().(type) {
			case *types.Pointer:
				if top || !listed {
					visit(u.Elem(), false)
				}
			case *types.Slice:
				visit(u.Elem(), false)
			case *types.Array:
				visit(u.Elem(), false)
			case *types.Map:
				visit(u.Key(), false)
				visit(u.Elem(), false)
			case *types.Signature:
				if !listed {
					targets.callbacks = append(targets.callbacks, t)
					for result := range u.Results().Variables() {
						visit(result.Type(), false)
					}
				}
			case *types.Chan:
				if !listed {
					visit(u.Elem(), false)
				}
			case *types.Struct:
				for _, f := range reachedFields(u, !listed, nil) {
					visit(f, false)
				}
			}
		}
		visit(arg.typ, true)
	}
}

// printsItself reports whether the verb %v calls one of these methods instead
// of printing the fields and elements of the value.
func printsItself(methods *types.MethodSet) bool {
	for _, name := range []string{"Error", "String"} {
		if m := methods.Lookup(nil, name); m != nil {
			fn, ok := m.Obj().(*types.Func)
			if ok && fn.Signature().Params().Len() == 0 && fn.Signature().Results().Len() == 1 &&
				types.Identical(fn.Signature().Results().At(0).Type(), types.Typ[types.String]) {
				return true
			}
		}
	}
	return false
}

// reachedFields returns the types of the fields whose methods reflection can
// call. The exported fields of an embedded struct are among them even if the
// struct itself is not exported. With pointers, that includes a struct behind
// an embedded pointer. outer holds the enclosing structs.
func reachedFields(st *types.Struct, pointers bool, outer []*types.Struct) (list []types.Type) {
	if slices.Contains(outer, st) {
		return nil
	}
	outer = append(outer, st)
	for f := range st.Fields() {
		t := f.Type()
		if pointers {
			t = pointee(t)
		}
		if f.Exported() {
			list = append(list, f.Type())
		} else if inner, ok := t.Underlying().(*types.Struct); ok && f.Embedded() {
			list = append(list, reachedFields(inner, pointers, outer)...)
		}
	}
	return list
}

// A single expression can supply a whole argument list.
func (s *source) argumentTypes(call *ast.CallExpr) []types.Type {
	var given []types.Type
	for _, x := range call.Args {
		t := s.info.TypeOf(x)
		if tuple, ok := t.(*types.Tuple); ok {
			for v := range tuple.Variables() {
				given = append(given, v.Type())
			}
		} else if t != nil {
			given = append(given, t)
		}
	}
	return given
}

// foreignArgs collects arguments passed through interfaces and type
// parameters, and interfaces and callbacks inside the other arguments.
func (s *source) foreignArgs(call *ast.CallExpr, fn *types.Func, id *ast.Ident) (args []foreignArg) {
	given := s.argumentTypes(call)
	gosource.SomeTerm(s.info.TypeOf(call.Fun), func(t types.Type) bool {
		sig, ok := t.(*types.Signature)
		if !ok {
			return false
		}
		last := sig.Params().Len() - 1
		for i, typ := range given {
			param := sig.Params().At(min(i, last)).Type()
			if sig.Variadic() && i >= last {
				param = param.Underlying().(*types.Slice).Elem()
				if slice, ok := typ.Underlying().(*types.Slice); ok && call.Ellipsis.IsValid() {
					typ = slice.Elem()
				}
			}
			if iface, ok := param.Underlying().(*types.Interface); ok {
				args = append(args, foreignArg{iface, typ})
			} else {
				args = append(args, elementArgs(param, map[types.Type]bool{})...)
			}
		}
		return false
	})
	bind := func(params *types.TypeParamList, given *types.TypeList) {
		for i := range min(params.Len(), given.Len()) {
			args = append(args, foreignArg{params.At(i).Constraint().Underlying().(*types.Interface), given.At(i)})
		}
	}
	bind(fn.Origin().Signature().TypeParams(), s.info.Instances[id].TypeArgs)
	if recv := fn.Signature().Recv(); recv != nil {
		if named, ok := types.Unalias(pointee(recv.Type())).(*types.Named); ok {
			bind(named.Origin().TypeParams(), named.TypeArgs())
		}
	}
	return args
}

// elementArgs finds interfaces and callbacks inside t. Visit each
// type once even in recursive or shared structures.
func elementArgs(t types.Type, seen map[types.Type]bool) (args []foreignArg) {
	if seen[t] {
		return nil
	}
	seen[t] = true
	switch u := t.Underlying().(type) {
	case *types.Signature:
		args = append(args, foreignArg{typ: t})
		// A callback can return a local value behind an interface,
		// even when the callback itself never synchronizes.
		for result := range u.Results().Variables() {
			args = append(args, elementArgs(result.Type(), seen)...)
		}
		return args
	case *types.Interface:
		return []foreignArg{{u, t}}
	case *types.Struct:
		for f := range u.Fields() {
			args = append(args, elementArgs(f.Type(), seen)...)
		}
		return args
	case *types.Map:
		return append(elementArgs(u.Key(), seen), elementArgs(u.Elem(), seen)...)
	case interface{ Elem() types.Type }:
		return elementArgs(u.Elem(), seen)
	}
	return nil
}

// methods returns the methods that the package declares in source order.
func (s *source) methods() []*types.Func {
	var list []*types.Func
	for fn := range s.functions {
		if fn.Signature().Recv() != nil {
			list = append(list, fn)
		}
	}
	slices.SortFunc(list, func(a, b *types.Func) int { return int(a.Pos() - b.Pos()) })
	return list
}

// holds returns the local types with a pointer that a value of interface type
// t can hold.
func (s *source) holds(t *types.Interface) (list []types.Type) {
	for _, held := range s.localTypes() {
		if implements(types.NewMethodSet(types.NewPointer(held)), t) {
			list = append(list, held)
		}
	}
	return list
}

// implements reports whether a type with these methods may implement t.
func implements(methods *types.MethodSet, t *types.Interface) bool {
	for want := range t.Methods() {
		m := methods.Lookup(want.Pkg(), want.Name())
		if m == nil || !gosource.MayMatchMethod(m.Obj().(*types.Func).Signature(), want.Signature()) {
			return false
		}
	}
	return true
}

// localTypes returns the types that the package defines, including inside
// functions, and the struct types that it writes out, whose embedded fields
// can have methods.
func (s *source) localTypes() []types.Type {
	if s.locals != nil {
		return s.locals
	}
	s.locals = []types.Type{}
	for _, file := range s.files {
		for n := range ast.Preorder(file) {
			switch n := n.(type) {
			case *ast.TypeSpec:
				if obj, ok := s.info.Defs[n.Name].(*types.TypeName); ok && !obj.IsAlias() && !types.IsInterface(obj.Type()) {
					s.locals = append(s.locals, obj.Type())
				}
			case *ast.StructType:
				if t := s.info.TypeOf(n); t != nil {
					s.locals = append(s.locals, t)
				}
			}
		}
	}
	return s.locals
}
