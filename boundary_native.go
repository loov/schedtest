package schedtest

import (
	"fmt"
	"go/token"
	"path/filepath"

	"golang.org/x/tools/go/ssa"
)

type nativeProjection struct {
	reject, invariant string
}

// A schedule made entirely of actor entries and explicit steps has the
// same boundaries in Go. Check every reachable function, including setup
// and callbacks. In particular a channel, a lock, or a deferred cleanup
// can block Go without returning control to the scheduler.
func explicitProjection(a *analysis) nativeProjection {
	bodies := make(map[*ssa.Function]bool)
	for _, fn := range a.functions {
		bodies[fn] = len(fn.Blocks) > 0
	}
	for _, fn := range a.functions {
		reject := func(pos token.Pos) nativeProjection {
			if !pos.IsValid() {
				pos = fn.Pos()
			}
			p := fn.Prog.Fset.Position(pos)
			return nativeProjection{reject: fmt.Sprintf("%s:%d: native projection needs explicit steps and acyclic functions", filepath.Base(p.Filename), p.Line)}
		}
		if !bodies[fn] {
			return reject(fn.Pos())
		}
		for _, block := range fn.Blocks {
			for _, next := range block.Succs {
				if next.Index <= block.Index {
					return reject(block.Instrs[len(block.Instrs)-1].Pos())
				}
			}
			for _, ins := range block.Instrs {
				var callee *ssa.Function
				switch x := ins.(type) {
				case *ssa.DebugRef, *ssa.Alloc, *ssa.BinOp, *ssa.Store, *ssa.FieldAddr,
					*ssa.MakeClosure, *ssa.Phi, *ssa.If, *ssa.Jump, *ssa.Return,
					*ssa.IndexAddr, *ssa.Slice:
				case *ssa.UnOp:
					if x.Op != token.MUL && x.Op != token.NOT && x.Op != token.SUB && x.Op != token.XOR {
						return reject(x.Pos())
					}
				case *ssa.Call:
					callee = x.Call.StaticCallee()
					op := intrinsicOf(callee)
					if !op.chooses() && !op.is("schedtest.Actor.Index") && !op.is("schedtest.Scenario.Go") &&
						!op.is("schedtest.Scenario.Group") && !op.is("schedtest.Scenario.Invariant") && !op.is("schedtest.Scenario.Eventually") {
						return reject(x.Pos())
					}
				default:
					return reject(ins.Pos())
				}
				for _, operand := range ins.Operands(nil) {
					switch v := (*operand).(type) {
					case *ssa.Global:
						return reject(ins.Pos())
					case *ssa.Function:
						if v != callee && !bodies[v] {
							return reject(ins.Pos())
						}
					}
				}
			}
		}
	}
	var plan nativeProjection
	if inv := a.invariant; inv != nil {
		p := inv.Prog.Fset.Position(inv.Pos())
		plan.invariant = fmt.Sprintf("%s:%d", filepath.Base(p.Filename), p.Line)
	}
	return plan
}
