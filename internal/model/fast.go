package model

import (
	"go/token"
	"go/types"

	"golang.org/x/tools/go/ssa"
)

// Common single-word instructions keep the same PCs as the SSA stream.
// A negative operand selects a literal. Zero opcode falls back to SSA.
type instruction struct {
	kind      opcode
	dst, x, y int32
}

type opcode uint8

const (
	slow opcode = iota
	address
	fieldLoad
	loadWord
	storeWord
	equal
	unequal
	add
	subtract
	nativeBlock
	jump
	branch
	lock
	unlock
	wait
	signal
	broadcast
)

func (f *frame) operand(i int32) word {
	if i < 0 {
		return f.literals[^i]
	}
	return f.regs[i]
}

func (p *program) lower(f *function) {
	f.fast = make([]instruction, len(f.code))
	f.keep = make([]*registerLayout, len(f.code))
	for pc, ins := range f.code {
		ok := true
		arg := func(x ssa.Value) int32 {
			if r, found := f.slots[x]; found {
				return int32(r)
			}
			if c, constant := x.(*ssa.Const); constant {
				f.literals = append(f.literals, p.constant(c))
				return -int32(len(f.literals))
			}
			ok = false
			return 0
		}
		target := func(index int) int32 {
			to := ins.Block().Succs[index]
			if _, hasPhi := to.Instrs[0].(*ssa.Phi); hasPhi {
				ok = false
			}
			return int32(f.start[to])
		}
		op := instruction{dst: int32(f.ops[pc].dst)}
		switch i := ins.(type) {
		case *ssa.FieldAddr:
			op.kind, op.x, op.y = address, arg(i.X), int32(f.ops[pc].offset)
			if pc+1 < len(f.code) {
				if next, yes := f.code[pc+1].(*ssa.UnOp); yes && next.Op == token.MUL && next.X == i && width(next.Type()) == 1 {
					op.kind = fieldLoad
				}
			}
		case *ssa.UnOp:
			if i.Op == token.MUL && width(i.Type()) == 1 {
				op.kind, op.x = loadWord, arg(i.X)
			}
		case *ssa.Store:
			if width(i.Val.Type()) == 1 {
				op.kind, op.x, op.y = storeWord, arg(i.Addr), arg(i.Val)
			}
		case *ssa.BinOp:
			switch i.Op {
			case token.ADD, token.SUB:
				t, ok := i.Type().Underlying().(*types.Basic)
				if !ok || (t.Kind() != types.Int && t.Kind() != types.Int64) {
					continue
				}
				op.kind = add
				if i.Op == token.SUB {
					op.kind = subtract
				}
			case token.EQL:
				op.kind = equal
			case token.NEQ:
				op.kind = unequal
			default:
				continue
			}
			op.x, op.y = arg(i.X), arg(i.Y)
		case *ssa.Call:
			switch f.ops[pc].call {
			case "sync.Mutex.Lock":
				op.kind = lock
			case "sync.Mutex.Unlock":
				op.kind = unlock
			default:
				op.kind = conditionCode(f.ops[pc].call)
				if op.kind == slow {
					continue
				}
			}
			op.x = arg(i.Call.Args[0])
		case *ssa.Jump:
			op.kind, op.dst = jump, target(0)
		case *ssa.If:
			op.kind, op.x, op.dst, op.y = branch, arg(i.Cond), target(0), target(1)
		}
		if ok {
			f.fast[pc] = op
		}
	}
}
