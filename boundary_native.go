package schedtest

import (
	"fmt"
	"go/token"
	"go/types"
	"path/filepath"
	"runtime"

	"github.com/loov/schedtest/internal/compiler"
	"github.com/loov/schedtest/internal/compiler/flow"
	"github.com/loov/schedtest/internal/search"
	"golang.org/x/tools/go/ssa"
)

// The builder holds the original SSA constant. The compiled test
// registers that constant as a Go value with its exact dynamic type.
type projection[P any] struct {
	Reject, Invariant, Assertion string
	Panic                        P
	NilPanic                     bool
}

// Generic instances may have no package on the SSA function. Consult
// the declaration only for ownership. The call graph and instruction
// checks must still use the body for the concrete type arguments.
func projectionLocal(fn *ssa.Function, pkg *types.Package) bool {
	if origin := fn.Origin(); origin != nil {
		fn = origin
	}
	return fn.Pkg != nil && fn.Pkg.Pkg == pkg
}

// A schedule made entirely of actor entries and explicit steps has the
// same boundaries in Go. Check every reachable function, including setup
// and callbacks. In particular a channel, a lock, or a deferred cleanup
// can block Go without returning control to the scheduler.
func explicitProjection(a *analysis) projection[*ssa.Const] {
	var plan projection[*ssa.Const]
	var fault ssa.Instruction
	hasInvariant := a.invariant != nil
	bodies := make(map[*ssa.Function]bool)
	for _, fn := range a.functions {
		bodies[fn] = len(fn.Blocks) > 0
	}
	// A repeated call to a checked helper is safe. A call back to a
	// function still on the current path needs a termination proof.
	active := make(map[*ssa.Function]bool)
	checked := make(map[*ssa.Function]bool)
	var check func(*ssa.Function) projection[*ssa.Const]
	check = func(fn *ssa.Function) projection[*ssa.Const] {
		if checked[fn] {
			return projection[*ssa.Const]{}
		}
		active[fn] = true
		reject := func(pos token.Pos, reason string) projection[*ssa.Const] {
			if !pos.IsValid() {
				pos = fn.Pos()
			}
			p := fn.Prog.Fset.Position(pos)
			return projection[*ssa.Const]{Reject: fmt.Sprintf("%s:%d: native projection %s", filepath.Base(p.Filename), p.Line, reason)}
		}
		if !bodies[fn] {
			return reject(fn.Pos(), "needs a function body")
		}
		// Short-circuit expressions can allocate a join before its
		// predecessors. In reverse postorder only cycles jump back
		// to a block we have already checked.
		blocks := flow.AfterPredecessors(fn)
		if len(blocks) != len(fn.Blocks) {
			return reject(fn.Pos(), "needs reachable blocks")
		}
		seen := make([]bool, len(blocks))
		for _, block := range blocks {
			seen[block.Index] = true
			for _, next := range block.Succs {
				if seen[next.Index] {
					return reject(block.Instrs[len(block.Instrs)-1].Pos(), "needs forward branches")
				}
			}
			for _, ins := range block.Instrs {
				var callee *ssa.Function
				switch x := ins.(type) {
				case *ssa.DebugRef, *ssa.Alloc, *ssa.MakeClosure, *ssa.Phi, *ssa.If, *ssa.Jump, *ssa.Return:
				case *ssa.Slice, *ssa.FieldAddr, *ssa.Store:
					fault = ins
				case *ssa.BinOp:
					if x.Op == token.QUO || x.Op == token.REM || x.Op == token.SHL || x.Op == token.SHR {
						fault = x
					}
				case *ssa.IndexAddr:
					// The type checker bounds constant array indices.
					// A slice still needs its length at run time.
					_, literal := x.Index.(*ssa.Const)
					if _, fixed := x.X.Type().Underlying().(*types.Pointer); !literal || !fixed {
						fault = x
					}
				case *ssa.UnOp:
					if x.Op == token.MUL {
						fault = x
					}
					if x.Op != token.MUL && x.Op != token.NOT && x.Op != token.SUB && x.Op != token.XOR {
						return reject(x.Pos(), "requires explicit steps")
					}
				case *ssa.MakeInterface:
					// Formatting a value with methods can run arbitrary Go.
					if !projectionScalar(a.root, x.X.Type()) {
						return reject(x.Pos(), "needs package-visible scalar panic or assertion operands")
					}
				case *ssa.ChangeInterface:
					if !compiler.NilPanicOperand(x) {
						return reject(x.Pos(), "needs a direct panic operand")
					}
				case *ssa.Panic:
					if plan.Panic != nil || plan.NilPanic {
						return reject(x.Pos(), "cannot distinguish multiple panic sites")
					}
					if compiler.IsNilPanic(x) {
						plan.NilPanic = true
						break
					}
					box, ok := x.X.(*ssa.MakeInterface)
					if !ok {
						return reject(x.Pos(), "needs a direct panic operand")
					}
					value, ok := box.X.(*ssa.Const)
					if !ok || value.Value == nil || !projectionScalar(a.root, value.Type()) {
						return reject(x.Pos(), "needs a constant scalar panic")
					}
					plan.Panic = value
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
						plan.Assertion = compiler.AssertionPrefix(fn, x.Pos())
					case op == nil && bodies[callee] && x.Call.Value == callee && projectionLocal(callee, a.root):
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
		return projection[*ssa.Const]{}
	}
	for _, fn := range a.functions {
		if failure := check(fn); failure.Reject != "" {
			return failure
		}
	}
	// Bounds and arithmetic faults share the modelPanic classification.
	// Require a unique source so no diagnostic text needs decoding.
	if (plan.Panic != nil || plan.NilPanic) && fault != nil {
		p := fault.Parent().Prog.Fset.Position(fault.Pos())
		return projection[*ssa.Const]{Reject: fmt.Sprintf("%s:%d: native projection cannot distinguish a runtime fault from an explicit panic", filepath.Base(p.Filename), p.Line)}
	}
	if inv := a.invariant; inv != nil {
		p := inv.Prog.Fset.Position(inv.Pos())
		plan.Invariant = fmt.Sprintf("%s:%d", filepath.Base(p.Filename), p.Line)
	}
	return plan
}

// Only emit a type that the generated package-level code can name.
// Resolve aliases here, before leaving the source type universe.
func projectionScalar(pkg *types.Package, typ types.Type) bool {
	basic, ok := typ.Underlying().(*types.Basic)
	if !ok || basic.Info()&(types.IsInteger|types.IsBoolean|types.IsString) == 0 {
		return false
	}
	if basic.Kind() == types.Bool && (pkg.Scope().Lookup("true") != nil || pkg.Scope().Lookup("false") != nil) {
		return false
	}
	switch t := types.Unalias(typ).(type) {
	case *types.Basic:
		return pkg.Scope().Lookup(t.Name()) == nil
	case *types.Named:
		return t.Obj().Parent() == pkg.Scope() && t.TypeArgs().Len() == 0 && t.NumMethods() == 0
	}
	return false
}

func matchesNativePanic(plan projection[any], actual error) bool {
	failure, ok := search.Find[*search.PanicFailure](actual)
	if !ok || failure.Origin != search.ActorPanic {
		return false
	}
	if plan.NilPanic {
		// A typed nil pointer has the same message but is a different value.
		value, ok := failure.Raw.(*runtime.PanicNilError)
		return ok && value != nil
	}
	return plan.Panic != nil && failure.Raw == plan.Panic
}

func (p projection[P]) matchesAssertion(want Violation, actual error) bool {
	failure, ok := search.Find[*search.PanicFailure](actual)
	if !ok || failure.Origin != search.ActorAssertion {
		return false
	}
	value, ok := failure.Payload.(Violation)
	return ok && Violation(p.Assertion)+value == want
}
