package contract

import (
	"go/ast"
	"go/token"
	"go/types"

	"github.com/loov/schedtest/internal/gosource"
)

// Some library calls dispatch methods of the program without receiving
// explicit callbacks. Keep the error hooks in step with internal/libmodel.
func (f *funcs) implicitCalls(fn *types.Func, call *ast.CallExpr, yield func(*ast.SelectorExpr)) bool {
	if len(call.Args) == 0 || fn == nil || fn.Pkg() == nil || fn.Signature().Recv() != nil {
		return false
	}
	lookup := fn.Pkg().Scope().Lookup
	errType := types.Universe.Lookup("error").Type()
	method := func(recv types.Type, name string, arg, result types.Type) bool {
		var params *types.Tuple
		if arg != nil {
			params = types.NewTuple(types.NewVar(token.NoPos, nil, "", arg))
		}
		results := types.NewTuple(types.NewVar(token.NoPos, nil, "", result))
		sig := types.NewSignatureType(nil, nil, nil, params, results, false)
		obj, _, _ := types.LookupFieldOrMethod(recv, false, f.pkg, name)
		m, _ := obj.(*types.Func)
		if !types.IsInterface(recv) && (m == nil || !gosource.MayMatchMethod(m.Signature(), sig)) {
			return false
		}
		if types.IsInterface(recv) || types.IsInterface(m.Signature().Recv().Type()) {
			f.implementations(types.NewFunc(token.NoPos, nil, name, sig), func(decl *ast.FuncDecl, _ *types.Signature) {
				f.follow(decl.Name, nil, yield)
			})
		} else if decl := f.decls[m.Origin().Pos()]; decl != nil {
			f.follow(decl.Name, nil, yield)
		}
		return true
	}
	switch fn.Pkg().Path() {
	case "fmt":
		switch types.Object(fn.Origin()) {
		case lookup("Sprint"), lookup("Sprintln"), lookup("Sprintf"), lookup("Errorf"):
			for _, arg := range f.assigned(call.Args) {
				t := f.bindingType(arg)
				if call.Ellipsis.IsValid() {
					if s, ok := t.Underlying().(*types.Slice); ok {
						t = s.Elem()
					}
				}
				method(t, "Error", nil, types.Typ[types.String])
				method(t, "String", nil, types.Typ[types.String])
			}
			return true
		}
	case "errors":
		t := f.bindingType(f.assigned(call.Args)[0])
		var hook string
		var arg types.Type
		switch types.Object(fn.Origin()) {
		case lookup("Unwrap"):
			method(t, "Unwrap", nil, errType)
			return true
		case lookup("Is"):
			hook, arg = "Is", errType
		case lookup("As"), lookup("AsType"):
			hook, arg = "As", types.Universe.Lookup("any").Type()
		default:
			return false
		}
		visit := func(recv types.Type) bool {
			method(recv, hook, arg, types.Typ[types.Bool])
			one := method(recv, "Unwrap", nil, errType)
			many := method(recv, "Unwrap", nil, types.NewSlice(errType))
			return one || many
		}
		// Either Unwrap method can expose arbitrary error values. One
		// interface dispatch covers the children at every depth.
		if visit(t) && !types.IsInterface(t) {
			visit(errType)
		}
		return true
	}
	return false
}
