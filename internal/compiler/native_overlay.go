package compiler

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/types"
	"path/filepath"
	"slices"
	"strings"
)

// nativeFile reports whether the file requests native method wrappers.
func nativeFile(file *ast.File) bool {
	for _, group := range file.Comments {
		for _, comment := range group.List {
			if comment.Text == "//schedtest:native" {
				return true
			}
		}
	}
	return false
}

// nativeCalls replaces just the callee and opening parenthesis. The receiver
// and arguments still run once in order before the gate. Preserving line
// numbers lets schedtest.Check find inline scenarios.
func (s *source) nativeCalls(file *ast.File, data []byte) []byte {
	imports := map[string]string{}
	for _, spec := range file.Imports {
		obj := s.info.Implicits[spec]
		if spec.Name != nil {
			obj = s.info.Defs[spec.Name]
		}
		name := obj.(*types.PkgName)
		imports[name.Imported().Path()] = name.Name()
	}
	var out bytes.Buffer
	offset := 0
	ast.Inspect(file, func(node ast.Node) bool {
		lit, ok := node.(*ast.FuncLit)
		if !ok {
			return true
		}
		sig := s.info.TypeOf(lit).(*types.Signature)
		if sig.Params().Len() != 1 || sig.Params().At(0).Type().String() != "*github.com/loov/schedtest.Actor" {
			return true
		}
		actor := sig.Params().At(0)
		ast.Inspect(lit.Body, func(node ast.Node) bool {
			switch n := node.(type) {
			case *ast.FuncLit:
				return false
			case *ast.CallExpr:
				sel, ok := n.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				selected := s.info.Selections[sel]
				if selected == nil || selected.Kind() != types.MethodVal {
					return true
				}
				method, _ := selected.Obj().(*types.Func)
				decl := s.functions[method]
				if decl == nil || !s.locksOnEntry(decl) {
					return true
				}
				id, ok := sel.X.(*ast.Ident)
				if !ok || len(selected.Index()) != 1 {
					s.fail(sel, "native overlay requires a direct method on a named variable")
				}
				first := s.fs.Position(n.Pos()).Offset
				out.Write(data[offset:first])
				s.nativeCall(&out, lit, actor, id, method, imports)
				offset = s.fs.Position(n.Lparen).Offset + 1
				out.Write(bytes.Repeat([]byte{'\n'}, bytes.Count(data[first:offset], []byte{'\n'})))
			}
			return true
		})
		return false
	})
	if offset == 0 {
		s.fail(file, "no direct calls to methods starting with sync.Mutex.Lock inside native actors")
	}
	out.Write(data[offset:])
	return out.Bytes()
}

// nativeCall emits a wrapper for a call from an actor literal to a native
// method.
func (s *source) nativeCall(out *bytes.Buffer, lit *ast.FuncLit, actor *types.Var, recv *ast.Ident, method *types.Func, imports map[string]string) {
	sig := method.Signature()
	ptr, ok := sig.Recv().Type().(*types.Pointer)
	if !ok || sig.Variadic() || sig.RecvTypeParams().Len() > 0 {
		s.fail(recv, "native overlay requires a non-generic pointer method without variadic parameters")
	}
	scope := s.info.Scopes[lit.Type].Innermost(recv.Pos())
	if _, obj := scope.LookupParent(actor.Name(), recv.Pos()); obj != actor {
		s.fail(recv, "name the actor parameter and keep it in scope")
	}
	qualify := func(pkg *types.Package) string {
		if pkg == s.pkg {
			return ""
		}
		name := imports[pkg.Path()]
		if name == "" || name == "." || name == "_" {
			s.fail(recv, "import "+pkg.Path()+" by name for the native method signature")
		}
		return name
	}
	prefix := "_sched"
	for {
		collision := false
		for id := range s.info.Defs {
			if strings.HasPrefix(id.Name, prefix) {
				collision = true
				break
			}
		}
		if !collision {
			break
		}
		prefix += "_"
	}
	var args, results []string
	var encode strings.Builder
	pos := s.fs.Position(recv.Pos())
	fmt.Fprintf(&encode, "%sState.String(%q);", prefix, fmt.Sprintf("%s:%d:%d", filepath.Base(pos.Filename), pos.Line, pos.Column))
	fmt.Fprintf(out, "func(%sRecv %s", prefix, types.TypeString(ptr, qualify))
	for i := range sig.Params().Len() {
		v := sig.Params().At(i)
		name := fmt.Sprintf("%s%d", prefix, i)
		args = append(args, name)
		fmt.Fprintf(out, ",%s %s", name, types.TypeString(v.Type(), qualify))
		if basicValue(v.Type()) {
			fmt.Fprintf(&encode, "%sState.Add(%q,%s);", prefix, name, name)
		}
	}
	for v := range sig.Results().Variables() {
		results = append(results, types.TypeString(v.Type(), qualify))
	}
	var locals []string
	for id, obj := range s.info.Defs {
		v, ok := obj.(*types.Var)
		if !ok || id.Pos() <= lit.Body.Lbrace || id.Pos() >= recv.Pos() || !basicValue(v.Type()) {
			continue
		}
		if _, visible := scope.LookupParent(id.Name, recv.Pos()); visible == v {
			locals = append(locals, id.Name)
		}
	}
	slices.Sort(locals)
	for _, name := range locals {
		fmt.Fprintf(&encode, "%sState.Add(%q,%s);", prefix, name, name)
	}
	label := types.TypeString(ptr.Elem(), qualify) + "." + method.Name()
	fmt.Fprintf(out, ")(%s){defer %s.Enter(%q,func(%sState *%s.State){%s})();", strings.Join(results, ","), actor.Name(), label, prefix, imports["github.com/loov/schedtest"], encode.String())
	if len(results) > 0 {
		out.WriteString("return ")
	}
	fmt.Fprintf(out, "%sRecv.%s(%s)}(", prefix, method.Name(), strings.Join(args, ","))
	if _, ok := s.info.TypeOf(recv).Underlying().(*types.Pointer); !ok {
		out.WriteString("&")
	}
	fmt.Fprintf(out, "%s,", recv.Name)
}
