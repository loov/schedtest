package compiler

import (
	"fmt"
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

type atomicOp struct {
	field       int
	kind, label string
}

// Match direct methods and package functions by declaration. A dynamic
// address cannot identify the world slot or the reduction mask.
func (e *emitter) atomicCall(x ssa.CallInstruction, fields map[ssa.Value]int) *atomicOp {
	if len(x.Common().Args) == 0 {
		return nil
	}
	id, ok := fields[x.Common().Args[0]]
	if !ok {
		return nil
	}
	kind, label := MatchAtomic(x, e.types[id])
	if kind == "" {
		return nil
	}
	return &atomicOp{id, kind, label}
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

func (e *emitter) planAtomics(b *body) {
	for _, ins := range b.code {
		if x, ok := ins.(ssa.CallInstruction); ok {
			if x.Value() != nil && b.results[x.Value()] != nil {
				continue
			}
			if op := e.atomicCall(x, b.captures); op != nil {
				if x.Value() == nil {
					if _, ok := x.(*ssa.Defer); !ok || op.kind != "Store" || b.end == 0 {
						fail(b.fn, x, "need direct call or deferred atomic store")
					}
				}
				if b.end == 0 && op.kind != "Load" {
					fail(b.fn, x, "atomic write in invariant")
				}
				if b.atomic == nil {
					b.atomic = map[ssa.Instruction]*atomicOp{}
				}
				b.atomic[x] = op
				continue
			}
		}
		for _, v := range ins.Operands(nil) {
			if id, ok := b.captures[*v]; ok && AtomicScalar(e.types[id]) != nil {
				fail(b.fn, ins, "need a direct scalar atomic operation")
			}
		}
	}
}

func (e *emitter) emitAtomic(g *gate, op *atomicOp, x ssa.CallInstruction, arg func(ssa.Value) string) {
	dst := fmt.Sprintf("s.W%d", op.field)
	if op.kind != "Store" {
		g.read |= 1 << op.field
	}
	if op.kind != "Load" {
		g.write |= 1 << op.field
	}
	EmitAtomic(e.line, op.kind, dst, x, arg)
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
