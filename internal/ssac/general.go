package ssac

import (
	"fmt"
	"go/token"
	"io"

	"golang.org/x/tools/go/ssa"
)

// FrameShape groups a short sequence of typed operations. Chunking keeps
// generated functions small even for unrolled loops. Only the code is
// shared. The binder supplies the current function's operands at each use.
type FrameShape [4]FrameOp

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

// Key has a fixed width. Empty slots are distinct from phi nodes.
func (s FrameShape) Key() string {
	var key [len(s)]byte
	for j, op := range s {
		key[j] = byte(op)
	}
	return string(key[:])
}

// Emit writes a binder and its resumable Go body. The method expression
// passed to each binding helper infers the instruction type. The body then
// calls the method directly, with no instruction lookup or type assertion.
func (s FrameShape) Emit(w io.Writer) {
	fmt.Fprintf(w, "func init(){st.RegisterSSABlock(%q,func(fn *st.SSAFunction,start int) st.SSABlock {\n", s.Key())
	for j, op := range s {
		switch op {
		case emptyOp, phiOp:
			continue
		case opJump, opIf, opMapUpdate, opStore, opGo, opCall, opDefer, opRunDefers, opReturn, opPanic, OperandCheckOp, channelOp:
			fmt.Fprintf(w, "i%d:=st.SSAAction(fn,start+%d,st.SSAOps{}.%s)\n", j, j, frameMethods[op])
		default:
			fmt.Fprintf(w, "i%d,o%d:=st.SSAValue(fn,start+%d,st.SSAOps{}.%s)\n", j, j, j, frameMethods[op])
		}
	}
	fmt.Fprintln(w, "return func(v *st.Executor,f *st.SSAFrame,pc int)bool{switch pc{")
	for j, op := range s {
		if op == emptyOp || op == phiOp {
			continue
		}
		fmt.Fprintf(w, "case %d:if v.SSAEnter(i%d){return true}\n", j, j)
		next := j+1 < len(s) && s[j+1] != emptyOp && s[j+1] != phiOp
		switch op {
		case opCall:
			if next {
				fmt.Fprintf(w, "if stop,next:=(st.SSAOps{}).CallNext(v,f,i%d);!next{return stop}\n", j)
				break
			}
			fallthrough
		case opJump, opIf, opGo, opRunDefers, opReturn, opPanic, channelOp:
			fmt.Fprintf(w, "return st.SSAOps{}.%s(v,f,i%d)\n", frameMethods[op], j)
			continue
		case opMapUpdate, opStore, opDefer, OperandCheckOp:
			fmt.Fprintf(w, "st.SSAOps{}.%s(v,f,i%d)\n", frameMethods[op], j)
		default:
			fmt.Fprintf(w, "f.SSAAssign(o%d,st.SSAOps{}.%s(v,i%d,o%d))\n", j, frameMethods[op], j, j)
		}
		if next {
			fmt.Fprintln(w, "fallthrough")
		} else {
			fmt.Fprintln(w, "return false")
		}
	}
	fmt.Fprintln(w, "};panic(\"invalid compiled continuation\")}})}")
}
