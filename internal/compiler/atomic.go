package compiler

import (
	"go/types"

	"golang.org/x/tools/go/ssa"
)

// A world contains the value of an atomic, never the noCopy wrapper.
// Keep its declared type until emission to reject copies and escaping
// addresses, including those of fields in shared records. Machine
// snapshots exclude uintptr, even when used as a counter.
var atomicWords = []struct {
	name string
	kind types.BasicKind
}{
	{"Bool", types.Bool},
	{"Int32", types.Int32},
	{"Int64", types.Int64},
	{"Uint32", types.Uint32},
	{"Uint64", types.Uint64},
}

// AtomicScalar returns the underlying word of a supported atomic wrapper.
func AtomicScalar(t types.Type) *types.Basic {
	n, ok := types.Unalias(t).(*types.Named)
	if !ok || n.Obj().Pkg() == nil || n.Obj().Pkg().Path() != "sync/atomic" {
		return nil
	}
	for _, word := range atomicWords {
		if n.Obj().Pkg().Scope().Lookup(word.name) == n.Obj() {
			return types.Typ[word.kind]
		}
	}
	return nil
}

// MatchAtomic recognizes package functions and methods on an address
// whose declared element type is t. An empty kind means no match.
func MatchAtomic(x ssa.CallInstruction, t types.Type) (kind, label string) {
	fn, ok := x.Common().Value.(*ssa.Function)
	if !ok || fn.Pkg == nil || fn.Pkg.Pkg.Path() != "sync/atomic" || len(x.Common().Args) == 0 {
		return "", ""
	}
	v := x.Common().Args[0]
	wrapped := AtomicScalar(t)
	for _, word := range atomicWords {
		scalar := types.Typ[word.kind]
		if wrapped != scalar && !types.Identical(t, scalar) {
			continue
		}
		for _, kind := range []string{"Load", "Store", "Swap", "CompareAndSwap", "Add", "And", "Or"} {
			name := kind + word.name
			if wrapped != nil {
				if !method(x, v, kind) {
					continue
				}
			} else if fn.Object() == nil || fn.Pkg.Pkg.Scope().Lookup(name) != fn.Object() {
				continue
			}
			return kind, "atomic." + name
		}
	}
	return "", ""
}

// EmitAtomic applies one operation to an ordinary Go word. The caller
// handles the scheduling point and has evaluated every argument.
func EmitAtomic(line func(string, ...any), kind, dst string, x ssa.CallInstruction, arg func(ssa.Value) string) {
	args := x.Common().Args
	switch kind {
	case "Load":
		line("%s=%s", arg(x.Value()), dst)
	case "Store":
		line("%s=%s", dst, arg(args[1]))
	case "Swap":
		line("%s,%s=%s,%s", arg(x.Value()), dst, dst, arg(args[1]))
	case "CompareAndSwap":
		line("if %s==%s{%s=%s;%s=true}else{%s=false}", dst, arg(args[1]), dst, arg(args[2]), arg(x.Value()), arg(x.Value()))
	case "Add":
		line("%s+=%s;%s=%s", dst, arg(args[1]), arg(x.Value()), dst)
	case "And":
		line("%s=%s;%s&=%s", arg(x.Value()), dst, dst, arg(args[1]))
	case "Or":
		line("%s=%s;%s|=%s", arg(x.Value()), dst, dst, arg(args[1]))
	default:
		panic("unknown scalar atomic operation")
	}
}
