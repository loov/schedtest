package schedtest

import (
	"fmt"
	"go/types"
	"runtime"
	"strconv"

	"golang.org/x/tools/go/ssa"
)

// runtimeError is a panic that Go raises as a runtime error, which a
// deferred function can recover. Its text is the one Go prints.
type runtimeError string

func (e runtimeError) Error() string { return string(e) }

// libraryPanic is a string that the standard library passes to panic. A
// deferred function recovers it as a string.
type libraryPanic string

const nilDereference runtimeError = "runtime error: invalid memory address or nil pointer dereference"

// indexBound is an index or slice bound with the signedness of its Go type,
// which decides whether a word with the top bit set is negative or large.
type indexBound struct {
	x        int64
	unsigned bool
}

// bound evaluates an index or slice bound, or returns x when the program
// leaves it out.
func (v *Executor) bound(value ssa.Value, x int64) indexBound {
	if value == nil {
		return indexBound{x: x}
	}
	return indexBound{v.eval(value), hasInfo(value.Type(), types.IsUnsigned)}
}

func (b indexBound) negative() bool { return b.x < 0 && !b.unsigned }

// above reports whether the bound is larger than n, which is not negative.
func (b indexBound) above(n int64) bool { return b.x > n || b.x < 0 && b.unsigned }

func (b indexBound) String() string {
	if b.unsigned {
		return strconv.FormatUint(uint64(b.x), 10)
	}
	return strconv.FormatInt(b.x, 10)
}

// indexError reports index j of the current instruction outside a value of
// length n.
func (v *Executor) indexError(j, n int64) runtimeError {
	index := indexBound{x: j}
	f := v.t.top()
	switch i := f.code[f.pc].(type) {
	case *ssa.IndexAddr:
		index.unsigned = hasInfo(i.Index.Type(), types.IsUnsigned)
	case *ssa.Index:
		index.unsigned = hasInfo(i.Index.Type(), types.IsUnsigned)
	}
	if index.negative() {
		return runtimeError(fmt.Sprintf("runtime error: index out of range [%v]", index))
	}
	return runtimeError(fmt.Sprintf("runtime error: index out of range [%v] with length %d", index, n))
}

// sliceError returns the error for x[low:high] or, when three is set,
// x[low:high:most], or "" when the bounds fit. limit is the capacity of a
// slice or the length of an array or a string, and what names it.
func sliceError(low, high, most indexBound, limit int64, what string, three bool) runtimeError {
	format := func(f string, args ...any) runtimeError {
		return runtimeError("runtime error: slice bounds out of range " + fmt.Sprintf(f, args...))
	}
	if three {
		switch {
		case most.negative():
			return format("[::%v]", most)
		case most.above(limit):
			return format("[::%v] with %s %d", most, what, limit)
		case high.negative():
			return format("[:%v:]", high)
		case high.above(most.x):
			return format("[:%v:%v]", high, most)
		case low.negative():
			return format("[%v::]", low)
		case low.above(high.x):
			return format("[%v:%v:]", low, high)
		}
		return ""
	}
	switch {
	case high.negative():
		return format("[:%v]", high)
	case high.above(limit):
		return format("[:%v] with %s %d", high, what, limit)
	case low.negative():
		return format("[%v:]", low)
	case low.above(high.x):
		return format("[%v:%v]", low, high)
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
