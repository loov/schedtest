package compiler

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/types"
	"strings"
)

// native wraps the original method, including blocking calls, with scheduling
// points outside its critical section.
func (s *source) native(b *bytes.Buffer, file *ast.File) error {
	count := 0
	var body bytes.Buffer
	imports := map[string]string{}
	deps := 0
	for _, d := range file.Decls {
		fn, ok := d.(*ast.FuncDecl)
		if !ok || fn.Recv == nil || fn.Body == nil || len(fn.Body.List) == 0 || !fn.Name.IsExported() {
			continue
		}
		obj := s.info.Defs[fn.Name].(*types.Func)
		sig := obj.Signature()
		ptr, ok := sig.Recv().Type().(*types.Pointer)
		if !ok {
			continue
		}
		named, ok := ptr.Elem().(*types.Named)
		if !ok || named.Obj().Name() != s.Native {
			continue
		}
		if !s.locksOnEntry(fn) {
			continue
		}
		if sig.Variadic() || named.TypeArgs().Len() > 0 {
			s.fail(fn, "native wrappers require non-generic, non-variadic methods")
		}
		qualify := func(pkg *types.Package) string {
			if pkg == obj.Pkg() {
				return ""
			}
			if pkg.Path() == "github.com/loov/schedtest" {
				return "schedtest"
			}
			if imports[pkg.Path()] == "" {
				// Import names share the package scope with its
				// declarations, so skip names the package uses.
				name := fmt.Sprintf("dep%d", deps)
				for deps++; s.pkg.Scope().Lookup(name) != nil; deps++ {
					name = fmt.Sprintf("dep%d", deps)
				}
				imports[pkg.Path()] = name
				fmt.Fprintf(b, "import %s %q\n", name, pkg.Path())
			}
			return imports[pkg.Path()]
		}
		count++
		wrapper := "scheduled" + upperFirst(s.Native) + fn.Name.Name
		if s.report != nil {
			fmt.Fprintf(s.report, "%s: %s gates native method entry\n", s.position(fn), wrapper)
		}
		var args []string
		fmt.Fprintf(&body, "\n// %[1]s schedules the native call before it takes the lock.\nfunc %[1]s(a *schedtest.Actor, w *%s", wrapper, s.Native)
		for i := range sig.Params().Len() {
			name := fmt.Sprintf("arg%d", i)
			args = append(args, name)
			fmt.Fprintf(&body, ",%s %s", name, types.TypeString(sig.Params().At(i).Type(), qualify))
		}
		body.WriteString(")(")
		for i := range sig.Results().Len() {
			if i > 0 {
				body.WriteString(",")
			}
			body.WriteString(types.TypeString(sig.Results().At(i).Type(), qualify))
		}
		fmt.Fprintf(&body, "){defer a.Enter(%q,", s.Native+"."+fn.Name.Name)
		var encoded bytes.Buffer
		for i, name := range args {
			param := sig.Params().At(i)
			if basicValue(param.Type()) {
				s.encode(&encoded, fn, param.Type(), name, "", 0, map[types.Type]bool{})
			} else if s.report != nil {
				fmt.Fprintf(s.report, "%s: include variable argument %s (%s) in Run.State\n", s.position(fn), param.Name(), param.Type())
			}
		}
		if encoded.Len() == 0 {
			body.WriteString("nil")
		} else {
			fmt.Fprintf(&body, "func(s *schedtest.State){%s}", encoded.Bytes())
		}
		body.WriteString(")()\n")
		if sig.Results().Len() > 0 {
			body.WriteString("return ")
		}
		fmt.Fprintf(&body, "w.%s(%s)}\n", fn.Name, strings.Join(args, ","))
	}
	if count == 0 {
		return fmt.Errorf("no exported methods starting with sync.Mutex.Lock for %q", s.Native)
	}
	b.Write(body.Bytes())
	return nil
}

// locksOnEntry checks whether the method's first statement acquires a lock.
func (s *source) locksOnEntry(fn *ast.FuncDecl) bool {
	if fn.Body == nil || len(fn.Body.List) == 0 {
		return false
	}
	first, ok := fn.Body.List[0].(*ast.ExprStmt)
	if !ok {
		return false
	}
	call, ok := first.X.(*ast.CallExpr)
	if !ok {
		return false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Lock" {
		return false
	}
	t := s.info.TypeOf(sel.X)
	if p, ok := t.(*types.Pointer); ok {
		t = p.Elem()
	}
	return t != nil && types.Unalias(t).String() == "sync.Mutex"
}
