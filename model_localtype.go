package schedtest

import (
	"go/ast"
	"go/token"
	"go/types"

	"golang.org/x/tools/go/ssa"
)

// implicitArgs recovers the enclosing function's type arguments for a
// local type. SSA creates a fresh, scopeless TypeName per instantiation,
// keeping its position but recording only the type's own arguments.
// Match that object in the declaring function, even when the value has
// since escaped through an interface.
func (p *program) implicitArgs(obj *types.TypeName) []types.Type {
	if obj.Parent() != nil || obj.Pkg() == nil || !obj.Pos().IsValid() {
		return nil
	}
	for _, fn := range p.functions {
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
	var contains func(types.Type) bool
	contains = func(t types.Type) bool {
		switch t := types.Unalias(t).(type) {
		case *types.Named:
			if t.Origin().Obj() == obj {
				return true
			}
			for a := range t.TypeArgs().Types() {
				if contains(a) {
					return true
				}
			}
		case *types.Map:
			return contains(t.Key()) || contains(t.Elem())
		case interface{ Elem() types.Type }:
			return contains(t.Elem())
		case *types.Struct:
			for f := range t.Fields() {
				if contains(f.Type()) {
					return true
				}
			}
		case *types.Tuple:
			for v := range t.Variables() {
				if contains(v.Type()) {
					return true
				}
			}
		case *types.Signature:
			return contains(t.Params()) || contains(t.Results())
		case *types.Interface:
			for m := range t.Methods() {
				if contains(m.Type()) {
					return true
				}
			}
		}
		return false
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

func numberLocalTypes(pkg *ssa.Package, files []*ast.File) {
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

func (p *program) localTypeNumber(obj *types.TypeName) int {
	if obj.Pkg() != nil && obj.Parent() != obj.Pkg().Scope() && len(p.functions) > 0 {
		if pkg := p.functions[0].Prog.Package(obj.Pkg()); pkg != nil {
			if locals, ok := pkg.Members[localTypesMember].(*localTypeNumbers); ok {
				return locals.byPos[obj.Pos()]
			}
		}
	}
	return 0
}
