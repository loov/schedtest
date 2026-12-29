package ssac

import (
	"fmt"
	"go/token"
	"io"

	"golang.org/x/tools/go/ssa"
)

// FrameShape groups a short sequence of typed operations. Chunking keeps
// generated functions small even for unrolled loops. Only the code is
// shared. The current frame supplies the operands at each use.
type FrameShape [8]FrameOp

type FrameOp byte

const (
	emptyOp FrameOp = iota
	phiOp
	channelOp
	opJump
	opIf
	opMapUpdate
	opStore
	opGo
	opCall
	opDefer
	opRunDefers
	opReturn
	opPanic
	OperandCheckOp
	opAlloc
	opMakeMap
	opLookup
	opRange
	opNext
	opMakeChan
	opMakeClosure
	opMakeInterface
	opTypeAssert
	opChangeInterface
	opChangeType
	opConvert
	opUnOp
	opBinOp
	opExtract
	opFieldAddr
	opField
	opIndexAddr
	opIndex
	opMakeSlice
	opSlice
)

var frameMethods = [...]string{
	channelOp:         "Communication",
	opJump:            "Jump",
	opIf:              "If",
	opMapUpdate:       "MapUpdate",
	opStore:           "Store",
	opGo:              "Go",
	opCall:            "Call",
	opDefer:           "Defer",
	opRunDefers:       "RunDefers",
	opReturn:          "Return",
	opPanic:           "Panic",
	OperandCheckOp:    "OperandCheck",
	opAlloc:           "Alloc",
	opMakeMap:         "MakeMap",
	opLookup:          "Lookup",
	opRange:           "Range",
	opNext:            "Next",
	opMakeChan:        "MakeChan",
	opMakeClosure:     "MakeClosure",
	opMakeInterface:   "MakeInterface",
	opTypeAssert:      "TypeAssert",
	opChangeInterface: "ChangeInterface",
	opChangeType:      "ChangeType",
	opConvert:         "Convert",
	opUnOp:            "UnOp",
	opBinOp:           "BinOp",
	opExtract:         "Extract",
	opFieldAddr:       "FieldAddr",
	opField:           "Field",
	opIndexAddr:       "IndexAddr",
	opIndex:           "Index",
	opMakeSlice:       "MakeSlice",
	opSlice:           "Slice",
}

// FrameInstruction classifies operations only while compiling or binding.
// Branches stage all phi inputs before entering the destination block.
func FrameInstruction(ins ssa.Instruction) (FrameOp, error) {
	switch i := ins.(type) {
	case *ssa.Phi:
		return phiOp, nil
	case *ssa.Send, *ssa.Select:
		return channelOp, nil
	case *ssa.Jump:
		return opJump, nil
	case *ssa.If:
		return opIf, nil
	case *ssa.MapUpdate:
		return opMapUpdate, nil
	case *ssa.Store:
		return opStore, nil
	case *ssa.Go:
		return opGo, nil
	case *ssa.Call:
		return opCall, nil
	case *ssa.Defer:
		return opDefer, nil
	case *ssa.RunDefers:
		return opRunDefers, nil
	case *ssa.Return:
		return opReturn, nil
	case *ssa.Panic:
		return opPanic, nil
	case *ssa.Alloc:
		return opAlloc, nil
	case *ssa.MakeMap:
		return opMakeMap, nil
	case *ssa.Lookup:
		return opLookup, nil
	case *ssa.Range:
		return opRange, nil
	case *ssa.Next:
		return opNext, nil
	case *ssa.MakeChan:
		return opMakeChan, nil
	case *ssa.MakeClosure:
		return opMakeClosure, nil
	case *ssa.MakeInterface:
		return opMakeInterface, nil
	case *ssa.TypeAssert:
		return opTypeAssert, nil
	case *ssa.ChangeInterface:
		return opChangeInterface, nil
	case *ssa.ChangeType:
		return opChangeType, nil
	case *ssa.Convert:
		return opConvert, nil
	case *ssa.UnOp:
		if i.Op == token.ARROW {
			return channelOp, nil
		}
		return opUnOp, nil
	case *ssa.BinOp:
		return opBinOp, nil
	case *ssa.Extract:
		return opExtract, nil
	case *ssa.FieldAddr:
		return opFieldAddr, nil
	case *ssa.Field:
		return opField, nil
	case *ssa.IndexAddr:
		return opIndexAddr, nil
	case *ssa.Index:
		return opIndex, nil
	case *ssa.MakeSlice:
		return opMakeSlice, nil
	case *ssa.Slice:
		return opSlice, nil
	}
	return emptyOp, fmt.Errorf("%s: unsupported frame instruction %T", ins.Parent().Prog.Fset.Position(ins.Pos()), ins)
}

// EndsBlock reports whether generated code must reload the continuation.
// A call can fall through on the same frame when it finishes immediately.
func (op FrameOp) EndsBlock() bool {
	switch op {
	case opJump, opIf, opGo, opRunDefers, opReturn, opPanic, channelOp:
		return true
	}
	return false
}

// Key packs all eight operation kinds into one word. Empty slots are
// distinct from phi nodes. The generated code uses the same keys on
// every architecture, including 32-bit and big-endian targets.
func (s FrameShape) Key() uint64 {
	var key uint64
	for _, op := range s {
		key = key<<8 | uint64(op)
	}
	return key
}

// Emit writes a resumable body shared by every occurrence of the shape.
// The frame supplies the current instruction and operands. A method
// expression gives the compiler the concrete instruction type.
func (s FrameShape) Emit(w io.Writer) {
	fmt.Fprintf(w, "case %#x: return func(v *st.Executor,f *st.Frame,pc int)bool{switch pc{\n", s.Key())
	for j, op := range s {
		if op == emptyOp || op == phiOp {
			continue
		}
		fmt.Fprintf(w, "case %d:if v.EnterInstruction(f){return true}\n", j)
		next := j+1 < len(s) && s[j+1] != emptyOp && s[j+1] != phiOp
		method := frameMethods[op]
		if op.EndsBlock() || op == opCall && !next {
			fmt.Fprintf(w, "return st.FrameOps{}.%s(v,f,st.CurrentAction(f,st.FrameOps{}.%s))\n", method, method)
			continue
		}
		switch op {
		case opUnOp, opStore, opFieldAddr, opIndexAddr:
			fmt.Fprintf(w, "f.%s(v)\n", method)
		case opCall:
			fmt.Fprintln(w, "if stop,next:=(st.FrameOps{}).CallNext(v,f,st.CurrentAction(f,st.FrameOps{}.Call));!next{return stop}")
		case opMapUpdate, opDefer, OperandCheckOp:
			fmt.Fprintf(w, "st.FrameOps{}.%s(v,f,st.CurrentAction(f,st.FrameOps{}.%s))\n", method, method)
		default:
			fmt.Fprintf(w, "i,o:=st.CurrentValue(f,st.FrameOps{}.%s);f.Assign(o,st.FrameOps{}.%s(v,i,o))\n", method, method)
		}
		if next {
			fmt.Fprintln(w, "fallthrough")
		} else {
			fmt.Fprintln(w, "return false")
		}
	}
	fmt.Fprintln(w, "};panic(\"invalid compiled continuation\")}")
}
