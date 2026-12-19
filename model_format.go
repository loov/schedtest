package schedtest

import (
	"errors"
	"fmt"
	"go/types"
	"strings"

	"golang.org/x/tools/go/ssa"
)

// formatArgs converts the variadic operands of a fmt call to host values
// that fmt prints the same way: strings, booleans, integers, nil and the
// text of modeled errors. Values whose type has methods fmt would call,
// such as String, are model limitations.
func (v *Executor) formatArgs(slice ssa.Value) []any {
	base, n, _, _ := v.slice(slice)
	values := make([]any, n)
	for i := range values {
		x := v.Load(base + int64(i))
		switch {
		case x == 0:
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
	return values
}

// sprintf formats like fmt.Sprintf and returns the operand index of a %w
// verb, or -1. Only fmt.Errorf accepts %w.
func (v *Executor) sprintf(format string, slice ssa.Value, errorf bool) (string, int) {
	wrap := wrappedOperand(format)
	if wrap >= 0 && !errorf {
		panic(limitation("%w outside fmt.Errorf"))
	}
	values := v.formatArgs(slice)
	if wrap >= 0 {
		format = strings.Replace(format, "%w", "%v", 1)
		if values[wrap] == nil {
			values[wrap] = "%!w(<nil>)"
		}
	}
	return fmt.Sprintf(format, values...), wrap
}

// errorf models fmt.Errorf with at most one %w.
func (v *Executor) errorf(args []ssa.Value) int64 {
	text, wrap := v.sprintf(v.text[v.eval(args[0])], args[1], true)
	msg := v.str(text)
	if wrap < 0 {
		return v.newError(msg, false, nil)
	}
	base, _, _, _ := v.slice(args[1])
	return v.newError(msg, false, []int64{v.Load(base + int64(wrap))})
}

// wrappedOperand returns the operand index of the single %w in format, or
// -1 without one. It rejects verbs whose output the host values would
// change: %T, %p and %#v print Go types, and %w only works in Errorf.
func wrappedOperand(format string) int {
	wrap, operand := -1, 0
	for i := 0; i < len(format); i++ {
		if format[i] != '%' {
			continue
		}
		i++
		start := i
		for i < len(format) && strings.IndexByte("+-# 0123456789.*[]", format[i]) >= 0 {
			if format[i] == '*' {
				operand++
			}
			i++
		}
		if i == len(format) {
			break
		}
		flags := format[start:i]
		switch verb := format[i]; {
		case verb == '%':
			continue
		case strings.Contains(flags, "["):
			panic(limitation("explicit fmt operand indexes are unsupported"))
		case verb == 'T' || verb == 'p' || verb == 'v' && strings.Contains(flags, "#"):
			panic(limitation(fmt.Sprintf("unsupported fmt verb %%%s%c", flags, verb)))
		case verb == 'w':
			if wrap >= 0 || flags != "" {
				panic(limitation("fmt.Errorf supports a single plain %w"))
			}
			wrap = operand
		}
		operand++
	}
	return wrap
}
