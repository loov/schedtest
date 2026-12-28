package schedtest

import (
	"fmt"
	"go/token"
	"go/types"
	"path/filepath"

	"github.com/loov/schedtest/internal/ssac"
	"golang.org/x/tools/go/ssa"
)

type nativeProjection struct {
	Reject, Invariant, Assertion string
}

// A schedule made entirely of actor entries and explicit steps has the
// same boundaries in Go. Check every reachable function, including setup
// and callbacks. In particular a channel, a lock, or a deferred cleanup
// can block Go without returning control to the scheduler.
func explicitProjection(a *analysis) nativeProjection {
	var plan nativeProjection
	hasInvariant := a.invariant != nil
	bodies := make(map[*ssa.Function]bool)
	for _, fn := range a.functions {
		bodies[fn] = len(fn.Blocks) > 0
	}
	// A repeated call to a checked helper is safe. A call back to a
	// function still on the current path needs a termination proof.
	active := make(map[*ssa.Function]bool)
	checked := make(map[*ssa.Function]bool)
	var check func(*ssa.Function) nativeProjection
	check = func(fn *ssa.Function) nativeProjection {
		if checked[fn] {
			return nativeProjection{}
		}
		active[fn] = true
		reject := func(pos token.Pos, reason string) nativeProjection {
			if !pos.IsValid() {
				pos = fn.Pos()
			}
			p := fn.Prog.Fset.Position(pos)
			return nativeProjection{Reject: fmt.Sprintf("%s:%d: native projection %s", filepath.Base(p.Filename), p.Line, reason)}
		}
		if !bodies[fn] {
			return reject(fn.Pos(), "needs a function body")
		}
		for _, block := range fn.Blocks {
			for _, next := range block.Succs {
				if next.Index <= block.Index {
					return reject(block.Instrs[len(block.Instrs)-1].Pos(), "needs forward branches")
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
						return reject(x.Pos(), "requires explicit steps")
					}
				case *ssa.MakeInterface:
					// Formatting a value with methods can run arbitrary Go.
					if _, ok := types.Unalias(x.X.Type()).(*types.Basic); !ok {
						return reject(x.Pos(), "needs basic assertion operands")
					}
				case *ssa.Call:
					callee = x.Call.StaticCallee()
					op := intrinsicOf(callee)
					switch {
					case op.chooses(), op.is("schedtest.Actor.Index"), op.is("schedtest.Scenario.Go"),
						op.is("schedtest.Scenario.Group"), op.is("schedtest.Scenario.Eventually"):
					case op.is("schedtest.Scenario.Invariant"):
						hasInvariant = true
					case op.is("schedtest.Actor.Fatal"), op.is("schedtest.Actor.Fatalf"):
						// Only one possible source of a Violation. Never infer
						// which assertion ran by parsing a diagnostic string.
						if plan.Assertion != "" {
							return reject(x.Pos(), "cannot distinguish multiple assertions")
						}
						plan.Assertion = ssac.AssertionPrefix(fn, x.Pos())
					case op == nil && bodies[callee] && x.Call.Value == callee && callee.Pkg != nil && callee.Pkg.Pkg == a.root:
						if active[callee] {
							return reject(x.Pos(), "cannot project recursive calls")
						}
						if failure := check(callee); failure.Reject != "" {
							return failure
						}
					default:
						return reject(x.Pos(), "does not support this call")
					}
					if hasInvariant && plan.Assertion != "" {
						return reject(x.Pos(), "cannot distinguish assertions from invariants")
					}
				default:
					return reject(ins.Pos(), "requires explicit steps")
				}
				for _, operand := range ins.Operands(nil) {
					switch v := (*operand).(type) {
					case *ssa.Global:
						return reject(ins.Pos(), "cannot isolate globals")
					case *ssa.Function:
						if v != callee && !bodies[v] {
							return reject(ins.Pos(), "needs a known callback")
						}
					}
				}
			}
		}
		delete(active, fn)
		checked[fn] = true
		return nativeProjection{}
	}
	for _, fn := range a.functions {
		if failure := check(fn); failure.Reject != "" {
			return failure
		}
	}
	if inv := a.invariant; inv != nil {
		p := inv.Prog.Fset.Position(inv.Pos())
		plan.Invariant = fmt.Sprintf("%s:%d", filepath.Base(p.Filename), p.Line)
	}
	return plan
}

func (p nativeProjection) matchesAssertion(want Violation, actual error) bool {
	failure, ok := find[*panicFailure](actual)
	if !ok || failure.origin != actorPanic {
		return false
	}
	value, ok := failure.payload.(Violation)
	return ok && Violation(p.Assertion)+value == want
}
