package compiler

import (
	"go/constant"
	"go/types"

	"golang.org/x/tools/go/ssa"
)

func (c *compiler) atomicOp(x ssa.CallInstruction) (kind, label string, storage *cell) {
	args := x.Common().Args
	if len(args) == 0 {
		return "", "", nil
	}
	v := c.cells[args[0]]
	if v == nil {
		return "", "", nil
	}
	kind, label = matchAtomic(x, v.typ)
	return kind, label, v
}

// Initialization has no scheduling points. Load must see the latest
// store, including stores through a different alias of the same word.
func (c *compiler) initialAtomic(x *ssa.Call) bool {
	kind, _, dst := c.atomicOp(x)
	switch kind {
	case "Store":
		src := x.Call.Args[1]
		if v := c.cells[src]; v != nil && v.input != "" {
			dst.input, dst.initial = v.input, nil
			return true
		}
		k := c.known(src)
		if k == nil {
			return false
		}
		dst.initial, dst.input = k, ""
	case "Load":
		if dst.input != "" {
			c.cells[x] = &cell{typ: x.Type(), input: dst.input}
			return true
		}
		c.constants[x] = dst.initial
		if dst.initial == nil {
			v := constant.MakeInt64(0)
			if types.Identical(x.Type(), types.Typ[types.Bool]) {
				v = constant.MakeBool(false)
			}
			c.constants[x] = ssa.NewConst(v, x.Type())
		}
	default:
		return false
	}
	return true
}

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

// atomicScalar returns the underlying word of a supported atomic wrapper.
func atomicScalar(t types.Type) *types.Basic {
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

// matchAtomic recognizes package functions and methods on an address
// whose declared element type is t. An empty kind means no match.
func matchAtomic(x ssa.CallInstruction, t types.Type) (kind, label string) {
	fn, ok := x.Common().Value.(*ssa.Function)
	if !ok || fn.Pkg == nil || fn.Pkg.Pkg.Path() != "sync/atomic" || len(x.Common().Args) == 0 {
		return "", ""
	}
	v := x.Common().Args[0]
	wrapped := atomicScalar(t)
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

// emitAtomic applies one operation to an ordinary Go word. The caller
// handles the scheduling point and has evaluated every argument.
func emitAtomic(line func(string, ...any), kind, dst string, x ssa.CallInstruction, arg func(ssa.Value) string) {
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
