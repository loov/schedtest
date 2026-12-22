package schedtest

import (
	"errors"
	"fmt"
	"go/types"
	"slices"
	"strings"
	"syscall"

	"golang.org/x/tools/go/ssa"
)

// formatArgs converts the variadic operands of a fmt call to host values
// that fmt prints the same way: strings, booleans, integers, nil, errno
// values and the text of modeled errors. Values whose type has methods
// fmt would call, such as String, are model limitations.
func (v *Executor) formatArgs(slice ssa.Value) []any {
	base, n, _, _ := v.slice(slice)
	values := make([]any, n)
	for i := range values {
		x := v.Load(base + int64(i))
		switch {
		case x == 0:
		case v.isErrno(x):
			values[i] = syscall.Errno(v.values[-stackBase-x][1])
		case v.builtinError(x):
			values[i] = errors.New(v.errorText(x))
		case kindOf(x) == wordBox:
			t := v.dynamicType(x)
			b, ok := t.Underlying().(*types.Basic)
			if !ok || b.Info()&(types.IsString|types.IsBoolean|types.IsInteger) == 0 || types.NewMethodSet(t).Len() > 0 {
				panic(limitation("unsupported fmt operand of type " + t.String()))
			}
			values[i] = v.formatArg(t, v.values[-stackBase-x][1])
		default:
			panic(limitation("unsupported fmt operand of type " + v.dynamicType(x).String()))
		}
	}
	checkOperands(values)
	return values
}

// checkOperands limits the text that fmt operands hold together. fmt itself
// caps the width of each verb.
func checkOperands(values []any) {
	n := int64(0)
	for _, x := range values {
		switch x := x.(type) {
		case string:
			n += int64(len(x))
		case error:
			n += int64(len(x.Error()))
		}
	}
	checkText("fmt operand text", n)
}

// customOperands reports whether an operand of a fmt call is an error of a
// custom type, whose Error method the model runs in Go. fmt calls Error only
// for some verbs, so an operand with another verb or none is a limitation.
// So are a Format method, which fmt prefers, and a nil pointer, for which
// fmt catches the panic of Error. A nil verbs formats every operand with
// %v.
func (v *Executor) customOperands(slice ssa.Value, verbs []byte) bool {
	base, n, _, _ := v.slice(slice)
	found := false
	for i := range n {
		x := v.Load(base + i)
		if kindOf(x) != wordBox || v.isErrno(x) || !types.Implements(v.dynamicType(x), errorType.Underlying().(*types.Interface)) {
			continue
		}
		t := v.dynamicType(x)
		_, pointer := t.Underlying().(*types.Pointer)
		switch {
		case verbs != nil && i >= int64(len(verbs)):
			panic(limitation("fmt operand of type " + t.String() + " without a verb"))
		case verbs != nil && !strings.ContainsRune("vsqxXw", rune(verbs[i])):
			panic(limitation(fmt.Sprintf("unsupported fmt verb %%%c for an error of type %s", verbs[i], t)))
		case types.NewMethodSet(t).Lookup(nil, "Format") != nil:
			panic(limitation("unsupported fmt operand of type " + t.String() + " with a Format method"))
		case pointer && v.values[-stackBase-x][1] == 0:
			panic(limitation("unsupported fmt operand, a nil error of type " + t.String()))
		}
		found = true
	}
	return found
}

// formatPanic explains why a panic in an Error method that a fmt call runs
// ends the path. fmt recovers it and prints it in place of the operand.
const formatPanic = "fmt operand with an Error method that panics"

// formatsErrors reports whether fn calls Error methods on behalf of fmt.
func formatsErrors(fn *ssa.Function) bool {
	return fn.Name() == "errorOperands" && fn.Pkg != nil && fn.Pkg.Pkg.Path() == libModelPath
}

// formatting reports whether the actor runs an Error method for fmt.
func (v *Executor) formatting() bool {
	return slices.ContainsFunc(v.t.frames, func(f frame) bool { return formatsErrors(f.fn) })
}

// sprintf formats like fmt.Sprintf and returns the operand index of a %w
// verb, or -1. Only fmt.Errorf accepts %w.
func (v *Executor) sprintf(format string, slice ssa.Value, errorf bool) (string, int) {
	verbs, at := operandVerbs(format)
	wrap := slices.Index(verbs, 'w')
	if wrap >= 0 && !errorf {
		panic(limitation("%w outside fmt.Errorf"))
	}
	values := v.formatArgs(slice)
	v.checkTypeNames(slice, verbs)
	if wrap >= 0 && wrap < len(values) {
		format = format[:at] + "v" + format[at+1:]
		if values[wrap] == nil {
			values[wrap] = "%!w(<nil>)"
		}
	}
	return fmt.Sprintf(format, values...), wrap
}

// checkTypeNames rejects operands whose host value has another type name
// than in Go. fmt prints the name when a verb does not fit its operand
// or an operand has no verb.
func (v *Executor) checkTypeNames(slice ssa.Value, verbs []byte) {
	base, n, _, _ := v.slice(slice)
	for i := range n {
		x := v.Load(base + i)
		if x == 0 || v.isErrno(x) {
			continue
		}
		t := v.dynamicType(x)
		if _, basic := types.Unalias(t).(*types.Basic); basic {
			continue
		}
		fits := "vsxXqw" // an error
		switch {
		case hasInfo(t, types.IsBoolean):
			fits = "vt"
		case hasInfo(t, types.IsInteger):
			fits = "vdboOxXcqU"
		case hasInfo(t, types.IsString):
			fits = "vsxXq"
		}
		// fmt names no type when '*' takes an operand of another kind.
		if i >= int64(len(verbs)) || verbs[i] != '*' && strings.IndexByte(fits, verbs[i]) < 0 {
			panic(limitation("fmt names the type of an operand of type " + t.String() + ", which the model does not keep"))
		}
	}
}

// errorf models fmt.Errorf with at most one %w. It formats the operands in
// text and wraps the one from operands. A %w without an operand wraps
// nothing.
func (v *Executor) errorf(format int64, text, operands ssa.Value) int64 {
	s, wrap := v.sprintf(v.text[format], text, true)
	msg := v.str(s)
	base, n, _, _ := v.slice(operands)
	if wrap < 0 || int64(wrap) >= n {
		return v.newError(msg, false, nil)
	}
	x := v.Load(base + int64(wrap))
	if x != 0 && !types.Implements(v.dynamicType(x), errorType.Underlying().(*types.Interface)) {
		panic(limitation("%w with an operand of type " + v.dynamicType(x).String() + ", which is not an error"))
	}
	return v.newError(msg, false, []int64{x})
}

// operandVerbs returns the verb of each operand in format, with '*' for a
// width or precision operand, and the position of the w in %w or -1. The
// verbs are not nil. It rejects verbs whose output the host values would
// change: %T, %p and %#v print Go types, and fmt.Errorf supports a single
// plain %w.
func operandVerbs(format string) (verbs []byte, wrap int) {
	verbs, wrap = []byte{}, -1
	for i := 0; i < len(format); i++ {
		if format[i] != '%' {
			continue
		}
		i++
		start := i
		for i < len(format) && strings.IndexByte("+-# 0123456789.*[]", format[i]) >= 0 {
			if format[i] == '*' {
				verbs = append(verbs, '*')
			}
			i++
		}
		if i == len(format) {
			break
		}
		flags, verb := format[start:i], format[i]
		switch {
		case strings.Contains(flags, "["):
			// An index moves the operand position even before %.
			panic(limitation("explicit fmt operand indexes are unsupported"))
		case verb == '%':
			continue
		case verb == 'T' || verb == 'p' || verb == 'v' && strings.Contains(flags, "#"):
			panic(limitation(fmt.Sprintf("unsupported fmt verb %%%s%c", flags, verb)))
		case verb == 'w':
			if wrap >= 0 || flags != "" {
				panic(limitation("fmt.Errorf supports a single plain %w"))
			}
			wrap = i
		}
		verbs = append(verbs, verb)
	}
	return verbs, wrap
}
