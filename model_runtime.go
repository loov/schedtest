package schedtest

import (
	"fmt"
	"go/types"
	"runtime"
)

// runtimeError is a panic that Go raises as a runtime error, which a
// deferred function can recover. Its text is the one Go prints.
type runtimeError string

func (e runtimeError) Error() string { return string(e) }

// libraryPanic is a string that the standard library passes to panic. A
// deferred function recovers it as a string.
type libraryPanic string

const nilDereference runtimeError = "runtime error: invalid memory address or nil pointer dereference"

// indexError reports index j outside a value of length n.
func indexError(j, n int64) runtimeError {
	return runtimeError(fmt.Sprintf("runtime error: index out of range [%d] with length %d", j, n))
}

// sliceError returns the error for x[low:high] or x[low:high:max], or ""
// when the bounds fit. When three is false, bound is the capacity, or the length
// of a string.
func sliceError(low, high, most, bound int64, three, text bool) runtimeError {
	what := "capacity"
	if text {
		what = "length"
	}
	format := func(f string, args ...any) runtimeError {
		return runtimeError("runtime error: slice bounds out of range " + fmt.Sprintf(f, args...))
	}
	if three {
		switch {
		case most < 0:
			return format("[::%d]", most)
		case most > bound:
			return format("[::%d] with capacity %d", most, bound)
		case high < 0:
			return format("[:%d:]", high)
		case high > most:
			return format("[:%d:%d]", high, most)
		case low < 0:
			return format("[%d::]", low)
		case low > high:
			return format("[%d:%d:]", low, high)
		}
		return ""
	}
	switch {
	case high < 0:
		return format("[:%d]", high)
	case high > bound:
		return format("[:%d] with %s %d", high, what, bound)
	case low < 0:
		return format("[%d:]", low)
	case low > high:
		return format("[%d:%d]", low, high)
	}
	return ""
}

// typeName returns the name the runtime prints for t, which has only the
// last element of an import path.
func typeName(t types.Type) string {
	if i, ok := t.Underlying().(*types.Interface); ok && i.Empty() && types.Unalias(t) == t.Underlying() {
		return "interface {}"
	}
	return types.TypeString(t, func(p *types.Package) string { return p.Name() })
}

// assertionError formats a failed type assertion of x, with static
// interface type from, to the type to as Go does.
func (v *Executor) assertionError(from types.Type, x int64, to types.Type) runtimeError {
	if x == 0 {
		// The runtime does not pass on the static type here.
		static := "interface"
		if !types.IsInterface(to) {
			static = typeName(from)
		}
		return runtimeError("interface conversion: " + static + " is nil, not " + typeName(to))
	}
	typ := v.dynamicType(x)
	if iface, ok := to.Underlying().(*types.Interface); ok {
		missing, _ := types.MissingMethod(typ, iface, true)
		if missing != nil {
			return runtimeError("interface conversion: " + typeName(typ) + " is not " + typeName(to) + ": missing method " + missing.Name())
		}
	}
	return runtimeError("interface conversion: " + typeName(from) + " is " + typeName(typ) + ", not " + typeName(to))
}

// recoverable returns the text of a host panic that Go lets a deferred
// function recover, and the dispatch table for the recovered value.
func (a *analysis) recoverable(e any) (msg string, table int64, ok bool) {
	switch e := e.(type) {
	case runtimeError:
		return string(e), a.runtimeError, true
	case libraryPanic:
		return string(e), a.panicString, true
	case runtime.Error:
		switch msg := e.Error(); msg {
		case "runtime error: integer divide by zero", "runtime error: negative shift amount",
			"runtime error: integer overflow":
			return msg, a.runtimeError, true
		}
	}
	return "", 0, false
}
