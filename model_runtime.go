package schedtest

import (
	"fmt"
	"go/types"
	"runtime"
	"strconv"
	"strings"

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

// typeName returns the name the runtime prints for t. It has only the last
// element of an import path, except in type arguments, and spells out the
// predeclared aliases.
func typeName(t types.Type) string {
	return writeType(t, (*types.Package).Name)
}

func writeType(t types.Type, qualify func(*types.Package) string) string {
	name := func(t types.Type) string { return writeType(t, qualify) }
	list := func(n int, at func(int) string, sep string) string {
		parts := make([]string, n)
		for i := range parts {
			parts[i] = at(i)
		}
		return strings.Join(parts, sep)
	}
	// Struct and interface types print as "struct { a int; b int }" and
	// "struct {}".
	body := func(kind string, n int, at func(int) string) string {
		if n == 0 {
			return kind + " {}"
		}
		return kind + " { " + list(n, at, "; ") + " }"
	}
	switch t := types.Unalias(t).(type) {
	case *types.Basic:
		return types.Typ[t.Kind()].String() // uint8 for byte
	case *types.Pointer:
		return "*" + name(t.Elem())
	case *types.Slice:
		return "[]" + name(t.Elem())
	case *types.Array:
		return fmt.Sprintf("[%d]%s", t.Len(), name(t.Elem()))
	case *types.Map:
		return "map[" + name(t.Key()) + "]" + name(t.Elem())
	case *types.Chan:
		elem := name(t.Elem())
		if inner, ok := types.Unalias(t.Elem()).(*types.Chan); ok && inner.Dir() == types.RecvOnly && t.Dir() != types.RecvOnly {
			elem = "(" + elem + ")"
		}
		return map[types.ChanDir]string{types.SendRecv: "chan ", types.SendOnly: "chan<- ", types.RecvOnly: "<-chan "}[t.Dir()] + elem
	case *types.Signature:
		params := list(t.Params().Len(), func(i int) string {
			p := t.Params().At(i).Type()
			if t.Variadic() && i == t.Params().Len()-1 {
				return "..." + name(p.Underlying().(*types.Slice).Elem())
			}
			return name(p)
		}, ", ")
		results := list(t.Results().Len(), func(i int) string { return name(t.Results().At(i).Type()) }, ", ")
		switch t.Results().Len() {
		case 0:
			return "func(" + params + ")"
		case 1:
			return "func(" + params + ") " + results
		}
		return "func(" + params + ") (" + results + ")"
	case *types.Struct:
		return body("struct", t.NumFields(), func(i int) string {
			f, text := t.Field(i), ""
			if !f.Embedded() {
				text = f.Name() + " "
			}
			text += name(f.Type())
			if tag := t.Tag(i); tag != "" {
				text += " " + strconv.Quote(tag)
			}
			return text
		})
	case *types.Interface:
		return body("interface", t.NumMethods(), func(i int) string {
			m := t.Method(i)
			text := m.Name() + strings.TrimPrefix(name(m.Type()), "func")
			if !m.Exported() {
				text = qualify(m.Pkg()) + "." + text
			}
			return text
		})
	case *types.Named:
		text := t.Obj().Name()
		if pkg := t.Obj().Pkg(); pkg != nil {
			text = qualify(pkg) + "." + text
		}
		if args := t.TypeArgs(); args.Len() > 0 {
			text += "[" + list(args.Len(), func(i int) string { return writeType(args.At(i), (*types.Package).Path) }, ",") + "]"
		}
		return text
	}
	return t.String()
}

// dynamicTypeName returns the name the runtime prints for the dynamic type
// of a non-nil interface word. The model keeps no Go type for built-in
// errors and contexts.
func (v *Executor) dynamicTypeName(x int64) string {
	switch kindOf(x) {
	case wordError:
		switch n := v.Load(errorTag - x + 1); {
		case n > 0:
			return "*fmt.wrapError"
		case n < 0:
			return "*errors.joinError"
		}
		return "*errors.errorString"
	case wordSentinel:
		if x == deadlineExceeded {
			return "context.deadlineExceededError"
		}
		if x == osDeadlineExceeded {
			return "*poll.DeadlineExceededError"
		}
		v.errorText(x) // refuses a sentinel that errors.New did not make
		return "*errors.errorString"
	case wordContext:
		switch {
		case x == backgroundContext:
			return "context.backgroundCtx"
		case x == todoContext:
			return "context.todoCtx"
		case v.Load(x+ctxKey) != 0:
			return "*context.valueCtx"
		case v.Load(x+ctxDone) == 0:
			return "context.withoutCancelCtx"
		}
		// A child has the deadline of its parent unless its own is earlier.
		var inherited int64
		if parent := v.cancelSource(v.Load(x + ctxParent)); parent > 0 {
			inherited = v.Load(parent + ctxDeadline)
		}
		if v.Load(x+ctxDeadline) != inherited {
			return "*context.timerCtx"
		}
		return "*context.cancelCtx"
	}
	return typeName(v.dynamicType(x))
}

// assertionError formats a failed type assertion of x, with static
// interface type from, to the type to as Go does.
func (v *Executor) assertionError(from types.Type, x int64, to types.Type) runtimeError {
	asserted := typeName(to)
	if x == 0 {
		// The runtime does not pass on the static type here.
		static := "interface"
		if !types.IsInterface(to) {
			static = typeName(from)
		}
		return runtimeError("interface conversion: " + static + " is nil, not " + asserted)
	}
	typ, concrete := v.dynamicType(x), v.dynamicTypeName(x)
	if iface, ok := to.Underlying().(*types.Interface); ok {
		missing, _ := types.MissingMethod(typ, iface, true)
		if missing != nil {
			return runtimeError("interface conversion: " + concrete + " is not " + asserted + ": missing method " + missing.Name())
		}
	}
	text := "interface conversion: " + typeName(from) + " is " + concrete + ", not " + asserted
	if concrete == asserted {
		if writeType(typ, (*types.Package).Path) != writeType(to, (*types.Package).Path) {
			text += " (types from different packages)"
		} else {
			text += " (types from different scopes)"
		}
	}
	return runtimeError(text)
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
