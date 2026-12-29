package typeinfo

import (
	"go/ast"
	"go/token"
	"go/types"

	"golang.org/x/tools/go/ssa"
)

// ImplicitArgs recovers the enclosing function's type arguments for a
// local type. SSA creates a fresh, scopeless TypeName per instantiation,
// keeping its position but recording only the type's own arguments.
// Match that object in the declaring function, even when the value has
// since escaped through an interface.
func ImplicitArgs(functions []*ssa.Function, obj *types.TypeName) []types.Type {
	if obj.Parent() != nil || obj.Pkg() == nil || !obj.Pos().IsValid() {
		return nil
	}
	for _, fn := range functions {
		decl := fn
		for decl.Parent() != nil {
			decl = decl.Parent()
		}
		node := decl.Syntax()
		if node == nil || obj.Pos() < node.Pos() || obj.Pos() >= node.End() {
			continue
		}
		if args := fn.TypeArgs(); len(args) > 0 && usesLocalType(fn, obj) {
			return args
		}
	}
	return nil
}

// usesLocalType looks inside composite types and type arguments, including
// the arguments of calls where the parameter does not occur in the signature.
func usesLocalType(fn *ssa.Function, obj *types.TypeName) bool {
	contains := func(t types.Type) bool {
		return typeMentions(t, func(t types.Type) bool {
			named, ok := t.(*types.Named)
			return ok && named.Origin().Obj() == obj
		})
	}
	var buf [8]*ssa.Value
	for _, b := range fn.Blocks {
		for _, ins := range b.Instrs {
			if v, ok := ins.(ssa.Value); ok && contains(v.Type()) {
				return true
			}
			for _, op := range ins.Operands(buf[:0]) {
				if *op == nil {
					continue
				}
				if contains((*op).Type()) {
					return true
				}
				if callee, ok := (*op).(*ssa.Function); ok {
					for _, arg := range callee.TypeArgs() {
						if contains(arg) {
							return true
						}
					}
				}
			}
		}
	}
	return false
}

// The compiler numbers local defined types in source order across the
// package, including blank declarations. Keep the numbers with the SSA
// package before Build discards its files. Positions survive substitution.
const localTypesMember = "go:local.types"

type localTypeNumbers struct {
	ssa.Member
	byPos map[token.Pos]int
}

// NumberLocals records local type numbers before SSA construction.
func NumberLocals(pkg *ssa.Package, files []*ast.File) {
	var numbers map[token.Pos]int
	for _, file := range files {
		ast.PreorderStack(file, nil, func(n ast.Node, stack []ast.Node) bool {
			spec, ok := n.(*ast.TypeSpec)
			if !ok || spec.Assign.IsValid() {
				return true
			}
			if _, local := stack[len(stack)-2].(*ast.DeclStmt); !local {
				return true
			}
			if numbers == nil {
				numbers = make(map[token.Pos]int)
			}
			numbers[spec.Name.Pos()] = len(numbers) + 1
			return true
		})
	}
	if numbers != nil {
		pkg.Members[localTypesMember] = &localTypeNumbers{pkg.Func("init"), numbers}
	}
}

// LocalNumber returns the compiler number of a local type or zero.
func LocalNumber(prog *ssa.Program, obj *types.TypeName) int {
	if obj.Pkg() != nil && obj.Parent() != obj.Pkg().Scope() {
		if pkg := prog.Package(obj.Pkg()); pkg != nil {
			if locals, ok := pkg.Members[localTypesMember].(*localTypeNumbers); ok {
				return locals.byPos[obj.Pos()]
			}
		}
	}
	return 0
}
