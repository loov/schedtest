//go:build !schedtest_compiledonly && !schedtest_ssa

package schedtest

import (
	"fmt"
	"go/token"
	"go/types"

	"golang.org/x/tools/go/ssa"
)

const compiledOnly = false

// runFrames runs the current actor until it parks, exits or panics with
// a runtime error that a deferred function may recover. It reports
// whether the actor started unwinding from such an error and the number
// of instructions run so far, which starts at start.
func (v *Executor) runFrames(start int) (unwound bool, steps int) {
	defer v.recoverFailure(&unwound)
	v.compiledPrefix = 0
	limit := v.stepLimit
frames:
	for steps = start; len(v.t.frames) > 0; steps++ {
		f := v.t.top()
		if f.unwind != 0 {
			// Propagating the last panic requires no more actor code.
			// Invoking another deferred call does.
			if len(f.defers) > 0 && steps >= limit {
				panic(limitation(fmt.Sprintf("no scheduling point within %d instructions", limit)))
			}
			if v.unwind(f) {
				return
			}
			continue
		}
		if !v.reference {
			// Only calls and returns change frames. They restart the
			// outer loop, which reloads the top frame.
			fast := f.fast
		dispatch:
			for ; steps < limit; steps++ {
				op := fast[f.pc]
				switch op.kind {
				case nativeRegion:
					// Regions check the budget at back edges. Reserve
					// enough for a final forward path, then interpret
					// one instruction at a time near the limit.
					budget := limit - steps - len(fast) + 1
					if budget <= 0 {
						break dispatch
					}
					steps += f.region(v, &f.pc, f.regs, f.literals, budget) - 1
					continue
				case nativeBlock:
					if int(op.x) > limit-steps {
						// An early instruction may panic within budget.
						break dispatch
					}
					f.native[f.pc](v, &f.pc, f.regs, f.literals)
					steps += int(op.x) - 1
					continue
				case integerOp:
					f.regs[op.dst] = v.Integer(token.Token(op.aux), f.operand(op.x), f.operand(op.y))
				case sliceAddress:
					f.regs[op.dst] = v.Index(f.operand(op.x), f.operand(op.y), int64(op.aux))
				case sliceLength:
					f.regs[op.dst] = v.Len(f.operand(op.x))
				case negate:
					f.regs[op.dst] = boolWord(f.operand(op.x) == 0)
				case slow:
					break dispatch
				case address, fieldLoad:
					base := f.operand(op.x)
					if base == 0 {
						panic(nilDereference)
					}
					addr := base + int64(op.y)
					f.regs[op.dst] = addr
					f.pc++
					// A bound block can replace the load that lowering
					// fused with this address.
					if op.kind == fieldLoad && fast[f.pc].kind == loadWord && steps+1 < limit {
						f.regs[fast[f.pc].dst] = v.Load(addr)
						f.pc++
						steps++
					}
					continue
				case loadWord:
					f.regs[op.dst] = v.Load(f.operand(op.x))
				case storeWord:
					v.Store(f.operand(op.x), f.operand(op.y))
				case equal:
					f.regs[op.dst] = boolWord(f.operand(op.x) == f.operand(op.y))
				case unequal:
					f.regs[op.dst] = boolWord(f.operand(op.x) != f.operand(op.y))
				case modeled:
					site := &f.ops[f.pc]
					x, out := v.operate(site.op, site.gap, &f.code[f.pc].(*ssa.Call).Call, words{f.operand(op.x)})
					if out != finished {
						if v.finish(f, x, out) {
							return
						}
						continue frames
					}
					f.regs[op.dst] = x
				case callFunc:
					call := &f.calls[op.x]
					if call.callee == nil {
						call.callee = v.function(call.fn)
					}
					var buf [8]int64
					args := buf[:0]
					for _, a := range call.args {
						args = append(args, f.operand(a))
					}
					v.push(call.callee, nil, args)
					continue frames
				case ret:
					if v.returnGap() {
						return
					}
					var x int64
					if op.aux != 0 {
						x = f.operand(op.x)
					}
					if len(v.t.frames) == 1 {
						v.t.stack = v.t.stack[:f.base]
						v.t.frames = v.t.frames[:0]
						v.result = x
						return false, steps
					}
					v.pop(x)
					continue frames
				case arrayAddress:
					shape := f.arrays[op.aux]
					f.regs[op.dst] = v.ArrayIndex(f.operand(op.x), f.operand(op.y), shape.n, shape.size)
				case narrowInteger:
					f.regs[op.dst] = narrowKind(v.Integer(token.Token(op.aux&0xff), f.operand(op.x), f.operand(op.y)), types.BasicKind(op.aux>>8))
				case jump:
					f.pc = f.target(op.dst)
					continue
				case branchOp:
					f.pc = f.target(op.successor(f.operand(op.x)))
					continue
				}
				f.pc++
				if op.branch && steps+1 < limit {
					f.pc = f.target(fast[f.pc].successor(f.regs[op.dst]))
					steps++
				}
			}
		}
		if steps >= limit {
			panic(limitation(fmt.Sprintf("no scheduling point within %d instructions", limit)))
		}
		if v.stepSSA(f) {
			return false, steps
		}
	}
	return false, steps
}

// stepSSA executes one instruction and reports whether the actor stopped.
func (v *Executor) stepSSA(f *frame) bool {
	ins := f.code[f.pc]
	if v.sharedMemory && (v.mode == inActor || v.mode == inContract && v.outer == inActor && v.keeps) && v.memoryGate(ins) {
		return true
	}
	if channelOp(ins) {
		return v.communicate()
	}
	switch i := ins.(type) {
	case *ssa.Jump:
		return frameOps{}.Jump(v, f, i)
	case *ssa.If:
		return frameOps{}.If(v, f, i)
	case *ssa.MapUpdate:
		return frameOps{}.MapUpdate(v, f, i)
	case *ssa.Store:
		return frameOps{}.Store(v, f, i)
	case *ssa.Go:
		return frameOps{}.Go(v, f, i)
	case *ssa.Call:
		return frameOps{}.Call(v, f, i)
	case *ssa.Defer:
		return frameOps{}.Defer(v, f, i)
	case *ssa.RunDefers:
		return frameOps{}.RunDefers(v, f, i)
	case *ssa.Return:
		return frameOps{}.Return(v, f, i)
	case *ssa.Panic:
		return frameOps{}.Panic(v, f, i)
	case *operandCheck:
		return frameOps{}.OperandCheck(v, f, i)
	default:
		value, ok := ins.(ssa.Value)
		if !ok {
			panic(limitation("unsupported instruction " + ins.String()))
		}
		op := &f.ops[f.pc]
		f.regs[op.dst] = v.value(value, op)
		f.pc++
	}
	return false
}

// value evaluates an SSA instruction that produces a register value.
func (v *Executor) value(x ssa.Value, op *operands) int64 {
	switch i := x.(type) {
	case *ssa.Alloc:
		return frameOps{}.Alloc(v, i, op)
	case *ssa.MakeMap:
		return frameOps{}.MakeMap(v, i, op)
	case *ssa.Lookup:
		return frameOps{}.Lookup(v, i, op)
	case *ssa.Range:
		return frameOps{}.Range(v, i, op)
	case *ssa.Next:
		return frameOps{}.Next(v, i, op)
	case *ssa.MakeChan:
		return frameOps{}.MakeChan(v, i, op)
	case *ssa.MakeClosure:
		return frameOps{}.MakeClosure(v, i, op)
	case *ssa.MakeInterface:
		return frameOps{}.MakeInterface(v, i, op)
	case *ssa.TypeAssert:
		return frameOps{}.TypeAssert(v, i, op)
	case *ssa.ChangeInterface:
		return frameOps{}.ChangeInterface(v, i, op)
	case *ssa.ChangeType:
		return frameOps{}.ChangeType(v, i, op)
	case *ssa.Convert:
		return frameOps{}.Convert(v, i, op)
	case *ssa.UnOp:
		return frameOps{}.UnOp(v, i, op)
	case *ssa.BinOp:
		return frameOps{}.BinOp(v, i, op)
	case *ssa.Extract:
		return frameOps{}.Extract(v, i, op)
	case *ssa.FieldAddr:
		return frameOps{}.FieldAddr(v, i, op)
	case *ssa.Field:
		return frameOps{}.Field(v, i, op)
	case *ssa.IndexAddr:
		return frameOps{}.IndexAddr(v, i, op)
	case *ssa.Index:
		return frameOps{}.Index(v, i, op)
	case *ssa.MakeSlice:
		return frameOps{}.MakeSlice(v, i, op)
	case *ssa.Slice:
		return frameOps{}.Slice(v, i, op)
	}
	panic(limitation(fmt.Sprintf("unsupported %T: %s", x, x)))
}
