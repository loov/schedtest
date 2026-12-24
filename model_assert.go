package schedtest

import (
	"fmt"
	"go/types"
	"strings"
	"syscall"

	"golang.org/x/tools/go/ssa"
)

// testHandle recognizes a testing.T handle even when captured through a
// pointer.
func testHandle(t types.Type) bool {
	if ptr, ok := types.Unalias(t).(*types.Pointer); ok {
		if inner, ok := types.Unalias(ptr.Elem()).(*types.Pointer); ok {
			ptr = inner
		}
		return special(ptr.Elem()) == "testing.T"
	}
	return false
}

// handle stands in for a captured *testing.T so replay can record a failure
// without calling the host test.
func (v *Executor) handle(t types.Type) int64 {
	elem := types.Unalias(t).(*types.Pointer).Elem()
	addr := v.allocate(1, elem)
	if _, ok := types.Unalias(elem).(*types.Pointer); ok {
		v.Store(addr, v.handle(elem))
	}
	return addr
}

// boxed tags an interface value for dispatch and for reading its dynamic
// type.
func (v *Executor) boxed(i *ssa.MakeInterface) int64 {
	x := v.eval(i.X)
	if x == 0 && mutexLocker(i) {
		return -stackBase - v.pack(v.locker, x)
	}
	if id := v.box[i]; id != 0 {
		return -stackBase - v.pack(id, x)
	}
	return x
}

// assertionMessage formats a failure from the actor's saved arguments. The
// model cannot call String or Error methods written in Go, so a named
// type such as time.Duration prints its underlying value and a custom error
// prints its type name.
func (v *Executor) assertionMessage(name string, args []ssa.Value) string {
	base, n, _, _ := v.slice(args[len(args)-1])
	values := make([]any, n)
	var size int64
	for i := range values {
		x := v.Load(base + int64(i))
		switch {
		case x == 0:
		case v.isErrno(x):
			values[i] = syscall.Errno(v.values[-stackBase-x][1])
		case v.builtinError(x):
			values[i] = v.errorLabel(x)
		case kindOf(x) == wordBox && !types.Implements(v.dynamicType(x), stringError.(*types.Interface)):
			values[i] = v.formatArg(v.dynamicType(x), v.values[-stackBase-x][1])
		default:
			values[i] = "(" + v.dynamicType(x).String() + ")"
		}
		size = checkOperand(size, values[i])
	}
	if strings.HasSuffix(name, "f") {
		return checkedSprintf(v.text[v.eval(args[1])], values)
	}
	return strings.TrimSuffix(fmt.Sprintln(values...), "\n")
}

// formatArg converts a boxed payload for fmt. It keeps the basic type,
// which fmt names when a verb does not fit.
func (v *program) formatArg(t types.Type, x int64) any {
	b, ok := t.Underlying().(*types.Basic)
	switch {
	case !ok:
		return "(" + t.String() + ")"
	case b.Info()&types.IsString != 0:
		return v.text[x]
	case b.Info()&types.IsBoolean != 0:
		return x != 0
	}
	switch b.Kind() {
	case types.Int:
		return int(x)
	case types.Int8:
		return int8(x)
	case types.Int16:
		return int16(x)
	case types.Int32:
		return int32(x)
	case types.Uint:
		return uint(x)
	case types.Uint8:
		return uint8(x)
	case types.Uint16:
		return uint16(x)
	case types.Uint32:
		return uint32(x)
	case types.Uint64:
		return uint64(x)
	case types.Uintptr:
		return uintptr(x)
	}
	return x
}
