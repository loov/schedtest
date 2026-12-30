// Package compiler provides SSA analysis and Go source generation shared
// by typed snapshots and managed frames.
// The package builder adds the generated code to a temporary test overlay.
package compiler

import (
	"fmt"
	"go/token"
	"go/types"
	"path/filepath"

	"golang.org/x/tools/go/ssa"
)

func site(fn *ssa.Function, p token.Pos) string {
	if !p.IsValid() {
		p = fn.Pos()
	}
	pos := fn.Prog.Fset.Position(p)
	return fmt.Sprintf("%s:%d", filepath.Base(pos.Filename), pos.Line)
}

// Diagnostic retains the logical source position, including //line
// directives, when an error crosses the specialization boundary.
type Diagnostic struct {
	Pos token.Position
	Err error
}

func (d *Diagnostic) Error() string { return d.Err.Error() }
func (d *Diagnostic) Unwrap() error { return d.Err }

func fail(fn *ssa.Function, ins ssa.Instruction, reason string) {
	p := fn.Pos()
	if ins != nil && ins.Pos().IsValid() {
		p = ins.Pos()
	}
	panic(&Diagnostic{Pos: fn.Prog.Fset.Position(p), Err: fmt.Errorf("%s: %s: %s", site(fn, p), fn, reason)})
}

// LockObservations records which lock state the model can observe.
// Analysis visits all reachable code, including registrations that
// specialization skips for the particular setup.
type LockObservations struct {
	TryLocks  bool
	TryWriter bool
	Holders   bool
	SyncState bool
}

// method identifies a call by its resolved declaration on the receiver's
// own method set. A promoted method or an indirect call cannot qualify.
func method(call ssa.CallInstruction, param ssa.Value, name string) bool {
	c := call.Common()
	if len(c.Args) == 0 || c.Args[0] != param {
		return false
	}
	fn := c.StaticCallee()
	obj, idx, _ := types.LookupFieldOrMethod(param.Type(), false, nil, name)
	return fn != nil && obj != nil && len(idx) == 1 && fn.Object() == obj
}

// Keep the declared integer type for SSA dispatch. Registers and
// arithmetic use its underlying width, including after a suspension.
// Containers, formatting and interfaces have their own type checks.
func registerScalar(t types.Type) bool {
	if scalar(t) {
		return true
	}
	b, ok := t.Underlying().(*types.Basic)
	return ok && b.Info()&types.IsInteger != 0
}

func scalar(t types.Type) bool {
	b, ok := t.(*types.Basic)
	return ok && b.Info()&(types.IsBoolean|types.IsInteger|types.IsString) != 0
}
