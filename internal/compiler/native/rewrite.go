package native

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/types"
	"path/filepath"
	"slices"
	"strings"

	"github.com/loov/schedtest/internal/gosource"
)

// nativeFile reports whether the file requests native method wrappers.
func nativeFile(file *ast.File) bool {
	for _, group := range file.Comments {
		for _, c := range group.List {
			if name, args, _ := gosource.Directive(c.Text); name == "native" && args == "" {
				return true
			}
		}
	}
	return false
}

// nativeCalls saves the actor and wraps native calls. The receiver
// and arguments still run once in order before the gate. Preserving line
// numbers lets schedtest.Check find inline scenarios.
func (reach *nativeReach) nativeCalls(file *ast.File, data []byte) []byte {
	s, prefix := reach.source, reach.prefix
	imports := map[string]*types.PkgName{}
	for _, spec := range file.Imports {
		obj := s.info.Implicits[spec]
		if spec.Name != nil {
			obj = s.info.Defs[spec.Name]
		}
		if name, ok := obj.(*types.PkgName); ok {
			imports[name.Imported().Path()] = name
		}
	}
	var out bytes.Buffer
	offset := 0
	stepped := map[*ast.Ident]bool{} // methods of the calls that walk rewrote
	// walk rewrites native calls made directly by an actor literal. Calls in
	// nested literals or go statements would run on another goroutine or
	// after the actor returns, so they are rejected rather than unwrapped.
	// It also rejects whatever else in the actor may run a native method,
	// which would run without a step.
	var walk func(root ast.Node, lit *ast.FuncLit, actor *types.Var, nested bool)
	walk = func(root ast.Node, lit *ast.FuncLit, actor *types.Var, nested bool) {
		ast.Inspect(root, func(node ast.Node) bool {
			switch n := node.(type) {
			case *ast.FuncLit:
				if n == root {
					return true
				}
				if a := s.actorParam(n); a != nil {
					// The parameter can change before a call or while a
					// deferred call waits. Keep the gate from actor entry.
					if a.Name() != "" && a.Name() != "_" {
						start := s.fs.Position(n.Body.Lbrace).Offset + 1
						out.Write(data[offset:start])
						fmt.Fprintf(&out, "%[1]sActor:=%s;_=%[1]sActor;", prefix, a.Name())
						offset = start
					}
					walk(n, n, a, nested)
					return false
				}
				if actor != nil {
					walk(n, lit, actor, true)
					return false
				}
			case *ast.DeferStmt:
				// Deferring the wrapper makes the method one call too
				// deep to recover the actor's panic.
				if actor == nil {
					break
				}
				if method := reach.nativeMethod(n.Call); method != nil {
					ast.Inspect(s.functions[method].Body, func(node ast.Node) bool {
						if call, ok := node.(*ast.CallExpr); ok && s.builtin(call, "recover") {
							s.fail(n, "a deferred native wrapper would prevent direct recovery in "+method.Name())
						}
						_, nested := node.(*ast.FuncLit)
						return !nested
					})
				}
			case *ast.GoStmt:
				// Even an actor literal cannot share its actor's gate with
				// the goroutine that starts it.
				if s.actorFunc(n.Call.Fun) || slices.ContainsFunc(n.Call.Args, s.actorFunc) || actor != nil && reach.nativeMethod(n.Call) != nil {
					s.fail(n, "native calls in go statements run on another goroutine; call the method from an actor")
				}
				// Also follow helpers that supply an actor callback indirectly.
				// The callback itself has wrappers, so a search for unwrapped
				// synchronization alone would skip it.
				if reach.search(n.Call.Fun, "go", callsActor, map[ast.Node]bool{}).name != "" {
					s.fail(n, "actor calls in nested function literals or helpers can share a gate with another goroutine")
				}
			case *ast.CallExpr:
				// A nested literal can run on a different goroutine. Calling
				// an actor there would still use the original actor's gate.
				if nested && s.actorFunc(n.Fun) {
					s.fail(n, "actor calls in nested function literals are unsupported")
				}
				if actor == nil {
					// A registered function value can come from an unmarked
					// sibling file. Its literal gets no wrappers there.
					for _, arg := range n.Args {
						if _, direct := ast.Unparen(arg).(*ast.FuncLit); !direct && s.actorFunc(arg) {
							found := reach.held(s.info.TypeOf(arg), nil, anySync, map[ast.Node]bool{})
							if found.name != "" {
								s.fail(arg, "this may run "+found.name+" without a step; put the actor in a file with //schedtest:native")
							}
						}
					}
					break
				}
				method := reach.nativeMethod(n)
				if method == nil {
					break
				}
				if nested {
					s.fail(n, "native calls in nested function literals are unsupported; call the method directly from the actor")
				}
				sel, ok := n.Fun.(*ast.SelectorExpr)
				if !ok {
					s.fail(n, "native overlay requires a call without parentheses around the method")
				}
				id, ok := sel.X.(*ast.Ident)
				if !ok || len(s.info.Selections[sel].Index()) != 1 {
					s.fail(sel, "native overlay requires a direct method on a named variable")
				}
				if len(n.Args) == 1 {
					if _, ok := s.info.TypeOf(n.Args[0]).(*types.Tuple); ok {
						s.fail(n.Args[0], "native overlay requires one expression per argument")
					}
				}
				first := s.fs.Position(n.Pos()).Offset
				out.Write(data[offset:first])
				s.nativeCall(&out, lit, actor, id, method, imports, prefix)
				stepped[sel.Sel] = true
				if inner := reach.covered(method, map[*types.Func]bool{}); inner.name != "" {
					s.fail(n, method.Name()+" runs "+inner.name+" without a step of its own; schedule this call by hand in a file without //schedtest:native")
				}
				offset = s.fs.Position(n.Lparen).Offset + 1
				out.Write(bytes.Repeat([]byte{'\n'}, bytes.Count(data[first:offset], []byte{'\n'})))
			}
			id, _ := node.(*ast.Ident)
			if stepped[id] {
				return true
			}
			if actor == nil {
				// A declared function can be an actor too.
				fn, ok := s.info.Uses[id].(*types.Func)
				if !ok || !takesActor(fn.Signature()) {
					return true
				}
			}
			if found := reach.from(node, anySync, map[ast.Node]bool{}); found.name != "" {
				s.fail(node, "this may run "+found.name+" without a step; call the method directly from a function literal that is the actor")
			}
			return true
		})
	}
	walk(file, nil, nil, false)
	if len(stepped) == 0 {
		s.fail(file, "no direct calls to methods that synchronize inside native actors")
	}
	out.Write(data[offset:])
	return out.Bytes()
}

// actorParam returns the parameter of a literal that takes only a
// *schedtest.Actor.
func (s *source) actorParam(lit *ast.FuncLit) *types.Var {
	sig, _ := s.info.TypeOf(lit).(*types.Signature)
	if sig == nil || !takesActor(sig) {
		return nil
	}
	return sig.Params().At(0)
}

func (s *source) actorFunc(x ast.Expr) bool {
	t := s.info.TypeOf(x)
	if t == nil {
		return false
	}
	return gosource.SomeTerm(t, func(t types.Type) bool {
		sig, ok := t.(*types.Signature)
		return ok && takesActor(sig)
	})
}

// takesActor reports whether the only parameter is a *schedtest.Actor.
func takesActor(sig *types.Signature) bool {
	return sig.Params().Len() == 1 && schedtestPointer(sig.Params().At(0).Type(), "Actor")
}

// nativeMethod returns the method a call selects when it synchronizes, by
// itself or through what it calls in the package. Methods of generic types
// resolve to their declaration so they are rejected instead of silently left
// unwrapped.
func (s *nativeReach) nativeMethod(call *ast.CallExpr) *types.Func {
	sel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if !ok {
		return nil
	}
	selected := s.info.Selections[sel]
	if selected == nil || selected.Kind() != types.MethodVal {
		return nil
	}
	method, _ := selected.Obj().(*types.Func)
	if method == nil {
		return nil
	}
	method = method.Origin()
	if types.IsInterface(method.Signature().Recv().Type()) || s.function(method, anySync, map[ast.Node]bool{}).name == "" {
		return nil
	}
	return method
}

// nativeCall emits a wrapper for a call from an actor literal to a native
// method.
func (s *source) nativeCall(out *bytes.Buffer, lit *ast.FuncLit, actor *types.Var, recv *ast.Ident, method *types.Func, imports map[string]*types.PkgName, prefix string) {
	sig := method.Signature()
	ptr, ok := types.Unalias(sig.Recv().Type()).(*types.Pointer)
	if !ok || sig.Variadic() || sig.RecvTypeParams().Len() > 0 {
		s.fail(recv, "native overlay requires a non-generic pointer method without variadic parameters")
	}
	scope := s.info.Scopes[lit.Type].Innermost(recv.Pos())
	if actor.Name() == "" || actor.Name() == "_" {
		s.fail(recv, "name the actor parameter")
	}
	// The wrapper is spliced in at the call, so each package must be
	// reachable by its import name at that position.
	pkgName := func(path string) string {
		name := imports[path]
		if name == nil || name.Name() == "." || name.Name() == "_" {
			s.fail(recv, "import "+path+" by name for the native method wrapper")
		}
		if _, obj := scope.LookupParent(name.Name(), recv.Pos()); obj != name {
			s.fail(recv, "the import name "+name.Name()+" is shadowed at this native call")
		}
		return name.Name()
	}
	qualify := func(pkg *types.Package) string {
		if pkg == s.pkg {
			return ""
		}
		return pkgName(pkg.Path())
	}
	// Even a wrapper that type-checks can change how an untyped
	// argument is boxed if a local type shadows a parameter type.
	spell := func(t types.Type) string {
		text := types.TypeString(t, qualify)
		tv, err := types.Eval(s.fs, s.pkg, recv.Pos(), text)
		if err != nil || !tv.IsType() || !types.Identical(tv.Type, t) {
			s.fail(recv, "the type "+text+" is shadowed or unavailable at this native call")
		}
		return text
	}
	var args, results []string
	var encode strings.Builder
	scalar := func(name string, t types.Type) {
		method, cast := scalarEncoding(t)
		if method == "" {
			return
		}
		if _, obj := scope.LookupParent(cast, recv.Pos()); obj != types.Universe.Lookup(cast) {
			// A local declaration shadows the conversion. State.Add
			// accepts all our scalars except uintptr. Convert it to
			// int64 to preserve every bit, checking the spelling too.
			value := name
			if types.Identical(t.Underlying(), types.Typ[types.Uintptr]) {
				value = spell(types.Typ[types.Int64]) + "(" + name + ")"
			}
			fmt.Fprintf(&encode, "%sState.Add(%q,%s);", prefix, name, value)
			return
		}
		fmt.Fprintf(&encode, "%sState.%s(%s(%s));", prefix, method, cast, name)
	}
	// A //line directive can give distinct calls the same location.
	pos := s.fs.PositionFor(recv.Pos(), false)
	fmt.Fprintf(&encode, "%sState.String(%q);", prefix, fmt.Sprintf("%s:%d", filepath.Base(pos.Filename), pos.Offset))
	fmt.Fprintf(out, "func(%sRecv %s", prefix, spell(ptr))
	for i := range sig.Params().Len() {
		v := sig.Params().At(i)
		name := fmt.Sprintf("%s%d", prefix, i)
		args = append(args, name)
		fmt.Fprintf(out, ",%s %s", name, spell(v.Type()))
		scalar(name, v.Type())
	}
	for v := range sig.Results().Variables() {
		results = append(results, spell(v.Type()))
	}
	// Encode the basic locals the actor declared before this call, walking
	// only the scopes between the call and the literal.
	var locals []string
	top := s.info.Scopes[lit.Type]
	for sc := scope; sc != nil; sc = sc.Parent() {
		for _, name := range sc.Names() {
			v, ok := sc.Lookup(name).(*types.Var)
			if !ok || v.Pos() <= lit.Body.Lbrace || v.Pos() >= recv.Pos() || !basicValue(v.Type()) {
				continue
			}
			if _, visible := scope.LookupParent(name, recv.Pos()); visible == v {
				locals = append(locals, name)
			}
		}
		if sc == top {
			break
		}
	}
	slices.Sort(locals)
	for _, name := range locals {
		_, v := scope.LookupParent(name, recv.Pos())
		scalar(name, v.Type())
	}
	// Match the labels of generated native wrappers, which do not depend
	// on how the test spells the receiver type.
	label := types.Unalias(ptr.Elem()).(*types.Named).Obj().Name() + "." + method.Name()
	fmt.Fprintf(out, ")(%s){defer %sActor.Enter(%q,func(%sState *%s.State){%s})();", strings.Join(results, ","), prefix, label, prefix, pkgName("github.com/loov/schedtest"), encode.String())
	if len(results) > 0 {
		out.WriteString("return ")
	}
	fmt.Fprintf(out, "%sRecv.%s(%s)}(", prefix, method.Name(), strings.Join(args, ","))
	if _, ok := s.typeOf(recv).Underlying().(*types.Pointer); !ok {
		out.WriteString("&")
	}
	fmt.Fprintf(out, "%s,", recv.Name)
}
