package schedtest

import (
	"fmt"
	"go/token"
	"go/types"
	"maps"
	"slices"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/loov/schedtest/internal/compiler/flow"
	"github.com/loov/schedtest/internal/modelruntime"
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

// testCaptures keeps a distinct variable for each capture but shares the
// handle for aliases of the same test parameter. A zero value stays nil.
func (v *executor) testCaptures(root *ssa.Function) []int64 {
	var args []int64
	handles := map[*ssa.Parameter]int64{}
	for _, free := range root.FreeVars {
		param, ok := v.testOrigin(free, free, map[ssa.Value]bool{})
		if !ok {
			panic(modelruntime.Limitation(fmt.Sprintf("%s: cannot determine captured testing handle %s", root.Prog.Fset.Position(free.Pos()), free.Name())))
		}
		if param != nil && handles[param] == 0 {
			handles[param] = v.allocate(1, param.Type().Underlying().(*types.Pointer).Elem())
		}
		x := handles[param]
		elem := free.Type().Underlying().(*types.Pointer).Elem()
		if _, ok := types.Unalias(elem).(*types.Pointer); ok {
			addr := v.allocate(1, elem)
			v.Store(addr, x)
			x = addr
		}
		args = append(args, x)
	}
	return args
}

// testOrigin follows a captured variable back to its sole initializer.
// The model cannot read the host closure to resolve ambiguous bindings.
func (a *analysis) testOrigin(free *ssa.FreeVar, x ssa.Value, seen map[ssa.Value]bool) (*ssa.Parameter, bool) {
	for !seen[x] {
		seen[x] = true
		switch v := x.(type) {
		case *ssa.Parameter:
			return a.testArgument(free, v, seen)
		case *ssa.Const:
			return nil, v.IsNil()
		case *ssa.FreeVar:
			fn := v.Parent()
			for _, ref := range *fn.Referrers() {
				if bind, ok := ref.(*ssa.MakeClosure); ok && bind.Fn == fn {
					x = bind.Bindings[slices.Index(fn.FreeVars, v)]
					break
				}
			}
		case *ssa.UnOp:
			if v.Op == token.MUL {
				x = v.X
			}
		case *ssa.Alloc:
			if _, ok := v.Type().Underlying().(*types.Pointer).Elem().Underlying().(*types.Pointer); !ok {
				return nil, false
			}
			store, ok := testCell(v, free.Parent())
			if !ok || store == nil {
				return nil, ok
			}
			x = store.Val
		default:
			return nil, false
		}
	}
	return nil, false
}

// A helper parameter can stand in for a reporting handle only if every
// call agrees on whether it is nil. Refuse indirect or mixed uses.
func (a *analysis) testArgument(free *ssa.FreeVar, param *ssa.Parameter, seen map[ssa.Value]bool) (*ssa.Parameter, bool) {
	fn := param.Parent()
	if fn.Pkg == nil || fn.Signature.Recv() != nil {
		return nil, false
	}
	index := slices.Index(fn.Params, param)
	var found bool
	var handle *ssa.Parameter
	if testEntry(fn) {
		// The driver supplies one non-nil argument. A direct caller
		// of the same test must agree with it.
		found, handle = true, param
	} else if _, ok := testCell(free, nil); !ok {
		return nil, false
	}
	for _, ins := range a.scope(fn.Pkg).handleRefs[fn] {
		refs := []ssa.Instruction{ins}
		if closure, ok := ins.(*ssa.MakeClosure); ok {
			refs = flow.Uses(closure)
		}
		for _, ref := range refs {
			call, ok := ref.(ssa.CallInstruction)
			if !ok {
				return nil, false
			}
			var arg *ssa.Parameter
			switch target := call.Common().StaticCallee(); {
			case target == fn:
				arg, ok = a.testOrigin(free, call.Common().Args[index], maps.Clone(seen))
			case intrinsicName(target) == "testing.T.Run":
				arg = param // testing supplies a fresh handle
			default:
				return nil, false
			}
			if !ok || found && (arg == nil) != (handle == nil) {
				return nil, false
			}
			found = true
			if arg != nil {
				handle = param
			}
		}
	}
	return handle, found
}

// testCell follows captures of a testing variable outside setup, where a
// second store can invalidate its initializer. With no setup it checks
// that the value only serves as a testing method receiver.
func testCell(x ssa.Value, setup *ssa.Function) (*ssa.Store, bool) {
	var store *ssa.Store
	for _, ref := range *x.Referrers() {
		switch use := ref.(type) {
		case *ssa.DebugRef:
		case *ssa.FieldAddr:
			if setup != nil || special(use.Type().Underlying().(*types.Pointer).Elem()) != "testing.common" {
				return nil, false
			}
		case *ssa.UnOp:
			if setup == nil {
				if _, ok := testCell(use, nil); !ok {
					return nil, false
				}
			}
		case *ssa.MakeClosure:
			fn := use.Fn.(*ssa.Function)
			for i, arg := range use.Bindings {
				if arg == x && fn != setup {
					if _, ok := testCell(fn.FreeVars[i], setup); !ok {
						return nil, false
					}
				}
			}
		case *ssa.Store:
			cell, ok := x.(*ssa.Alloc)
			if !ok || store != nil || use.Addr != x || use.Block() != cell.Block() {
				return nil, false
			}
			store = use
		default:
			return nil, false
		}
	}
	if store != nil {
		block := store.Block()
		for _, ref := range *x.Referrers() {
			if _, debug := ref.(*ssa.DebugRef); !debug && ref.Block() == block &&
				slices.Index(block.Instrs, ref) < slices.Index(block.Instrs, ssa.Instruction(store)) {
				return nil, false
			}
		}
	}
	return store, true
}

// boxed tags an interface value for dispatch and for reading its dynamic
// type.
func (v *executor) boxed(i *ssa.MakeInterface) int64 {
	x := v.eval(i.X)
	if x == 0 && mutexLocker(i) {
		return -stackBase - v.pack(v.locker, x)
	}
	if len(v.t.frames) > 0 {
		if box, ok := v.t.top().copies[i].(*ssa.MakeInterface); ok {
			i = box
		}
	}
	if id := v.box[i]; id != 0 {
		return v.interfaceBox(id, x, v.boxStorage[i])
	}
	return x
}

// maxMessage bounds the message of a failed assertion. The state has to
// hold it as one string together with the position of the failure. The
// operands take at most half, which leaves room for the text around them.
const maxMessage = maxText / 2

// assertionMessage formats a failure from the actor's saved arguments. The
// model cannot call String or Error methods written in Go, so a named
// type such as time.Duration prints its underlying value and a custom error
// prints its type name. The assertion has failed whatever its message says,
// so a message the model cannot build must not turn into a limitation.
func (v *executor) assertionMessage(name string, args []ssa.Value) string {
	base, n, _, _ := v.slice(args[len(args)-1])
	values := make([]any, n)
	var size int64
	var excess bool
	for i := range values {
		x := v.Load(base + int64(i))
		// Many errors could each build a long text only to drop it, so
		// print no more of them after the first excess.
		if !excess || !v.builtinError(x) {
			var value any
			total := size
			if withinLimits(func() {
				value = v.assertionOperand(x)
				total = checkOperand(size, value)
			}) && total <= maxMessage/2 {
				values[i], size = value, total
				continue
			}
			excess = true
		}
		values[i] = "(error)"
		if !v.builtinError(x) {
			values[i] = "(" + v.dynamicType(x).String() + ")"
		}
	}
	var text string
	if strings.HasSuffix(name, "f") {
		format := v.text[v.eval(args[1])]
		if strings.Contains(format, "T") {
			withinLimits(func() {
				format, values = v.assertionTypes(format, values, base)
			})
		}
		text = assertionText(format, values)
	} else {
		text = strings.TrimSuffix(fmt.Sprintln(values...), "\n")
	}
	return cutText(text, maxMessage)
}

// Host values carry only the underlying scalar. Substitute the model's
// dynamic type name for %T. Expand indexes in use order since another
// verb or a width can refer to the same value.
func (v *executor) assertionTypes(format string, values []any, base int64) (string, []any) {
	var out strings.Builder
	var args []any
	arg, start := 0, 0
	var size int64
	indexed := false
	take := func() {
		checkText("assertion arguments", 16*int64(len(args)+1))
		if arg < len(values) {
			args = append(args, values[arg])
			arg++
		} else {
			// A missing star operand must still produce BADWIDTH or
			// BADPREC, even if a later index selects an argument.
			args = append(args, nil)
		}
	}
	for i := 0; i < len(format); i++ {
		if format[i] != '%' {
			continue
		}
		i++
		invalid := false
		formatFields(format, &i, func(at int, n int64) {
			indexed = true
			out.WriteString(format[start:at])
			start = i
			if n < 1 || n > int64(len(values)) {
				invalid = true
				return
			}
			arg = int(n) - 1
		}, func(bool) int64 { take(); return 0 })
		if i == len(format) {
			break
		}
		if format[i] == '%' {
			continue
		}
		if invalid || arg >= len(values) {
			// Neither error consumes a value. Keep the width and
			// precision operands, then isolate the diagnostic so a
			// later indexed argument cannot make this verb valid.
			checkText("assertion format", int64(out.Len()+i-start+16))
			out.WriteString(format[start:i])
			if invalid {
				out.WriteString("[0]")
				start = i
			} else {
				verb, width := utf8.DecodeRuneInString(format[i:])
				out.WriteString("%!")
				out.WriteRune(verb)
				out.WriteString("(MISSING)")
				i += width - 1
				start = i + 1
			}
			continue
		}
		take()
		if format[i] != 'T' {
			continue
		}
		if x := v.Load(base + int64(arg-1)); x != 0 {
			name := v.dynamicTypeName(x)
			size = checkOperand(size, name)
			args[len(args)-1] = name
			out.WriteString(format[start:i])
			out.WriteByte('s')
			start = i + 1
		}
	}
	out.WriteString(format[start:])
	if !indexed {
		args = append(args, values[arg:]...)
	}
	return out.String(), args
}

// cutText returns at most limit bytes of text without splitting a character.
func cutText(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	for i := range utf8.UTFMax {
		if utf8.RuneStart(text[limit-i]) {
			return text[:limit-i]
		}
	}
	return text[:limit] // not UTF-8
}

// assertionOperand converts an argument of an assertion for fmt.
func (v *executor) assertionOperand(x int64) any {
	switch {
	case x == 0:
		return nil
	case v.isErrno(x):
		return syscall.Errno(v.values[-stackBase-x][1])
	case v.builtinError(x):
		return v.errorLabel(x)
	case kindOf(x) == wordBox && !types.Implements(v.dynamicType(x), stringError.(*types.Interface)):
		return v.formatArg(v.dynamicType(x), v.values[-stackBase-x][1])
	}
	return "(" + v.dynamicType(x).String() + ")"
}

// A bad index is part of the assertion diagnostic. Let fmt describe it
// only if even the largest possible fields fit. Never retry a formatting
// operation that already exceeded a model limit.
func assertionText(format string, values []any) string {
	text := format
	withinLimits(func() {
		if !checkPadding(format, values) {
			var size int64
			for _, x := range values {
				size = checkOperand(size, x)
			}
			// Dynamic widths and precisions are at most a million. fmt
			// checks literal numbers before consuming their last digit.
			// Decline the fallback for larger literals anywhere, since
			// a broken index can change how fmt reads subsequent verbs.
			fieldSize := 0
			for i := 0; i < len(format); i++ {
				if c := format[i]; c >= '0' && c <= '9' {
					fieldSize = fieldSize*10 + int(c-'0')
					if fieldSize > 1e6 {
						return
					}
				} else {
					fieldSize = 0
				}
			}
			const field = 4_100_000 // width and precision twice for a complex number
			verbs := int64(strings.Count(format, "%"))
			checkText("assertion", (verbs+1)*(field+10*size)+100*int64(len(values))+int64(len(format)))
		}
		s := fmt.Sprintf(format, values...)
		checkText("a string", int64(len(s)))
		text = s
	})
	return text
}

// withinLimits runs f and reports false if it hit a model limitation.
func withinLimits(f func()) (ok bool) {
	defer func() {
		switch e := recover().(type) {
		case nil, modelruntime.Limitation:
		default:
			panic(e)
		}
	}()
	f()
	return true
}

// formatArg converts a boxed payload for fmt. It keeps the basic type,
// which fmt names when a verb does not fit.
func (v *modelExecution) formatArg(t types.Type, x int64) any {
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
	case types.Float32:
		return float32(floatValue(b.Kind(), x))
	case types.Float64:
		return floatValue(b.Kind(), x)
	case types.Complex64:
		return complex64(v.complexValue(b.Kind(), x))
	case types.Complex128:
		return v.complexValue(b.Kind(), x)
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
