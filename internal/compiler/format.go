package compiler

import (
	"fmt"
	"go/constant"
	"go/token"
	"go/types"
	"slices"
	"strings"

	"golang.org/x/tools/go/ssa"
)

// Only the resulting string can cross a later suspension. The
// operands themselves may have been evaluated before an earlier one.
type formatOp struct {
	format *ssa.Const
	args   []ssa.Value
	bound  int
}

// Reserve more than the syscall error table's longest message or
// the fallback decimal representation of an unknown error number.
const errnoText = 4096

func errno(t types.Type) bool {
	n, ok := t.(*types.Named)
	return ok && n.Obj().Pkg() != nil && n.Obj().Pkg().Path() == "syscall" && n.Obj().Pkg().Scope().Lookup("Errno") == n.Obj()
}

// formats retains the operands and result bounds of private formatting
// calls. A linked file declares one alias for each named scalar type.
type formats struct {
	host          *types.Package
	printf, errno bool
	formatTypes   []*types.Named
	calls         map[ssa.Value]*formatOp
}

func (e *formats) Declare(src *Source) {
	if e.errno {
		src.Line(`import @syscall "syscall"`)
	}
	for i, t := range e.formatTypes {
		src.Line("type @formatType%dSSA = %s", i, t.Obj().Name())
	}
}

func (e *formats) UsesFmt() bool { return e.printf }

func (e *formats) Plan(pkg *types.Package, call *ssa.Call, omit map[ssa.Instruction]bool) (err error) {
	defer func() {
		if v := recover(); v != nil {
			if d, ok := v.(*Diagnostic); ok {
				err = d
				return
			}
			panic(v)
		}
	}()
	e.planFormat(pkg, omit, call)
	return nil
}

func (e *formats) Lookup(v ssa.Value) (args []ssa.Value, bound int, ok bool) {
	if op := e.calls[v]; op != nil {
		return op.args, op.bound, true
	}
	return nil, 0, false
}

func (e *formats) Expression(call *ssa.Call, arg func(ssa.Value) string) string {
	return e.expression(e.calls[call], arg)
}

func (e *formats) planFormat(pkg *types.Package, omit map[ssa.Instruction]bool, call *ssa.Call) {
	fn, ok := call.Call.Value.(*ssa.Function)
	if !ok || fn.Pkg == nil || fn.Object() == nil {
		return
	}
	args := call.Call.Args
	var op formatOp
	switch {
	case fn.Pkg.Pkg.Path() == "fmt" && fn.Pkg.Pkg.Scope().Lookup("Sprintf") == fn.Object():
		c := literalFormat(omit, call, args[0])
		if c == nil || !simpleFormat(constant.StringVal(c.Value), nil) {
			fail(call.Parent(), call, "need a bounded constant format")
		}
		op.format = c
		// No widths, precision or indexed arguments. Allow for missing
		// verbs, extra arguments, type names and quoted string bytes.
		var size int
		op.args, size = e.formatArgs(pkg, omit, call)
		op.bound = 16*len(constant.StringVal(c.Value)) + 128*len(op.args) + 10*size
		e.printf = true
	case len(args) == 1 && errno(args[0].Type()) && method(call, args[0], "Error"):
		if _, ok := args[0].(*ssa.Const); !ok {
			return
		}
		e.errno = true
		op.args = args
		op.bound = errnoText
	default:
		return
	}
	if e.calls == nil {
		e.calls = map[ssa.Value]*formatOp{}
	}
	e.calls[call] = &op
}

// Also accept a format selected at a constant index from a literal.
// The backing must have no other users or writes.
func literalFormat(omit map[ssa.Instruction]bool, call *ssa.Call, v ssa.Value) *ssa.Const {
	if c, ok := v.(*ssa.Const); ok {
		return c
	}
	load, ok := v.(*ssa.UnOp)
	if !ok || load.Op != token.MUL || singleUser(load) != call {
		return nil
	}
	addr, ok := load.X.(*ssa.IndexAddr)
	if !ok || singleUser(addr) != load {
		return nil
	}
	i, ok := staticIndex(addr.Index)
	if !ok {
		return nil
	}
	args := privateArgs(omit, addr.X, addr, call)
	if i >= len(args) {
		return nil
	}
	c, _ := args[i].Val.(*ssa.Const)
	omit[addr], omit[load] = true, true
	return c
}

// assertionOperand recovers the scalar boxed by a private argument
// store. Assertions print its underlying value. Errors use separate
// formatting rules and cannot take this path.
func assertionOperand(store *ssa.Store) ssa.Value {
	box, ok := store.Val.(*ssa.MakeInterface)
	if !ok || singleUser(box) != store || !registerScalar(box.X.Type()) || types.Implements(box.X.Type(), types.Universe.Lookup("error").Type().Underlying().(*types.Interface)) {
		return nil
	}
	return box.X
}

// The generated alias resolves in the original package. An overlay can
// introduce a type, change its representation or remove a String method.
func (e *formats) canAlias(pkg *types.Package, t *types.Named) bool {
	if t.Obj().Parent() != pkg.Scope() || t.TypeArgs().Len() != 0 || t.NumMethods() != 0 {
		return false
	}
	if e.host == nil || e.host == pkg {
		return true
	}
	obj, ok := e.host.Scope().Lookup(t.Obj().Name()).(*types.TypeName)
	if !ok || obj.IsAlias() {
		return false
	}
	host, ok := obj.Type().(*types.Named)
	return ok && host.TypeParams().Len() == 0 && host.NumMethods() == 0 &&
		types.Identical(host.Underlying(), t.Underlying())
}

// Do not dispatch to a user method. Sprintf can keep the concrete
// type of a named constant and report it on a verb mismatch. Actor
// assertions use the model's underlying scalar representation.
func (e *formats) formatArgs(pkg *types.Package, omit map[ssa.Instruction]bool, call *ssa.Call) ([]ssa.Value, int) {
	stores := privateArgs(omit, call.Call.Args[len(call.Call.Args)-1], call, call)
	args := make([]ssa.Value, len(stores))
	text := 0
	reject := func() { fail(call.Parent(), call, "need bounded scalar formatting arguments") }
	for i, store := range stores {
		box, ok := store.Val.(*ssa.MakeInterface)
		if !ok || singleUser(box) != store || !basicScalar(box.X.Type().Underlying()) {
			reject()
		}
		x := box.X
		c, literal := x.(*ssa.Const)
		if !basicScalar(x.Type()) {
			t, ok := x.Type().(*types.Named)
			if !literal || !ok {
				reject()
			}
			switch {
			case errno(t):
				e.errno = true
				text += errnoText
			case e.canAlias(pkg, t):
				if !slices.Contains(e.formatTypes, t) {
					e.formatTypes = append(e.formatTypes, t)
				}
				text += len(t.Obj().Name()) + len(pkg.Name()) + 1
			default:
				reject()
			}
		}
		if x.Type().Underlying().(*types.Basic).Info()&types.IsString != 0 {
			if literal {
				text += len(constant.StringVal(c.Value))
			} else if op := e.calls[x]; op != nil {
				text += op.bound
			} else {
				reject()
			}
		}
		if text > 1<<20 {
			reject()
		}
		args[i] = x
		omit[box] = true
	}
	return args, text
}

func (e *formats) expression(op *formatOp, arg func(ssa.Value) string) string {
	if op.format == nil {
		return Fragment("@syscall.Errno(%s).Error()", arg(op.args[0]))
	}
	var args []string
	for _, v := range op.args {
		t := v.Type().String()
		if errno(v.Type()) {
			t = pattern("@syscall.Errno")
		} else if n, ok := v.Type().(*types.Named); ok {
			t = Fragment("@formatType%dSSA", slices.Index(e.formatTypes, n))
		}
		args = append(args, fmt.Sprintf("%s(%s)", t, arg(v)))
	}
	return Fragment("@fmt.Sprintf(%s,[]any{%s}...)", arg(op.format), strings.Join(args, ","))
}
