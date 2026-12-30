package schedtest

import (
	"context"
	"errors"
	"fmt"
	"go/types"
	"os"
	"reflect"
	"strconv"
	"strings"

	"github.com/loov/schedtest/internal/compiler/typeinfo"
	"golang.org/x/tools/go/ssa"
)

func panicNilPointer(t types.Type) bool {
	ptr, ok := types.Unalias(t).(*types.Pointer)
	return ok && isSpecial(ptr.Elem(), "runtime", "PanicNilError")
}

func assertionPointer(t types.Type) bool {
	ptr, ok := types.Unalias(t).(*types.Pointer)
	return ok && isSpecial(ptr.Elem(), "runtime", "TypeAssertionError")
}

// A TypeAssertionError keeps the identities of the types in the failed
// assertion. Distinct local types can produce identical error text.
type assertionPanic struct {
	from, concrete, to types.Type
	text               string
}

func (e assertionPanic) same(other assertionPanic) bool {
	return types.Identical(e.from, other.from) && types.Identical(e.concrete, other.concrete) && types.Identical(e.to, other.to)
}

func (p *modelExecution) assertionID(e assertionPanic) int64 {
	for i, prev := range p.assertions {
		if e.same(prev) {
			return int64(i + 1)
		}
	}
	p.assertions = append(p.assertions, e)
	return int64(len(p.assertions))
}

func (v *Executor) assertionText(addr int64) int64 {
	id := v.Load(addr)
	if id == 0 {
		panic(nilDereference)
	}
	return v.str(v.assertions[id-1].text)
}

// runtimeError is a panic that Go raises as a runtime error, which a
// deferred function can recover. Its text is the one Go prints.
type runtimeError string

func (e runtimeError) Error() string { return string(e) }

// libraryPanic is a string that the standard library passes to panic. A
// deferred function recovers it as a string.
type libraryPanic string

const (
	nilDereference  runtimeError = "runtime error: invalid memory address or nil pointer dereference"
	divideByZero    runtimeError = "runtime error: integer divide by zero"
	integerOverflow runtimeError = "runtime error: integer overflow"
	negativeShift   runtimeError = "runtime error: negative shift amount"
)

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

type plainPanic string

type unhashablePanic struct {
	text  string
	table int64
}

type boundsPanic struct {
	text        string
	index       indexBound
	limit, code int64
}

const (
	outsideIndex int64 = iota
	outsideLength
	outsideCap
	outsideHigh
	outsideThreeLength
	outsideThreeCap
	outsideThreeMax
	outsideThreeHigh
)

// indexError reports index j of the current instruction outside a value of
// length n.
func (v *Executor) indexError(j, n int64) *boundsPanic {
	index := indexBound{x: j}
	f := v.t.top()
	switch i := f.code[f.pc].(type) {
	case *ssa.IndexAddr:
		index.unsigned = hasInfo(i.Index.Type(), types.IsUnsigned)
	case *ssa.Index:
		index.unsigned = hasInfo(i.Index.Type(), types.IsUnsigned)
	}
	if index.negative() {
		return &boundsPanic{fmt.Sprintf("runtime error: index out of range [%v]", index), index, n, outsideIndex}
	}
	return &boundsPanic{fmt.Sprintf("runtime error: index out of range [%v] with length %d", index, n), index, n, outsideIndex}
}

// sliceError checks the bounds from right to left, as Go does.
func sliceError(low, high, most indexBound, limit int64, capacity, three bool) *boundsPanic {
	format := func(x indexBound, y, code int64, f string, args ...any) *boundsPanic {
		return &boundsPanic{"runtime error: slice bounds out of range " + fmt.Sprintf(f, args...), x, y, code}
	}
	what, code := "length", outsideLength
	if capacity {
		what, code = "capacity", outsideCap
	}
	if three {
		code += outsideThreeLength - outsideLength
		switch {
		case most.negative():
			return format(most, limit, code, "[::%v]", most)
		case most.above(limit):
			return format(most, limit, code, "[::%v] with %s %d", most, what, limit)
		case high.negative():
			return format(high, most.x, outsideThreeMax, "[:%v:]", high)
		case high.above(most.x):
			return format(high, most.x, outsideThreeMax, "[:%v:%v]", high, most)
		case low.negative():
			return format(low, high.x, outsideThreeHigh, "[%v::]", low)
		case low.above(high.x):
			return format(low, high.x, outsideThreeHigh, "[%v:%v:]", low, high)
		}
		return nil
	}
	switch {
	case high.negative():
		return format(high, limit, code, "[:%v]", high)
	case high.above(limit):
		return format(high, limit, code, "[:%v] with %s %d", high, what, limit)
	case low.negative():
		return format(low, high.x, outsideHigh, "[%v:]", low)
	case low.above(high.x):
		return format(low, high.x, outsideHigh, "[%v:%v]", low, high)
	}
	return nil
}

// runtimeTypeName returns the name the runtime prints for t. It has only the last
// element of an import path, except in type arguments, and spells out the
// predeclared aliases.
func (p *modelExecution) runtimeTypeName(t types.Type) string {
	return p.writeType(t, false)
}

// Type arguments use the compiler's LinkString, even in a printed type.
func (p *modelExecution) writeType(t types.Type, link bool) string {
	qualify := (*types.Package).Name
	if link {
		qualify = linkPrefix
	}
	name := func(t types.Type) string { return p.writeType(t, link) }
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
		if inner, ok := types.Unalias(t.Elem()).(*types.Chan); ok && inner.Dir() == types.RecvOnly && t.Dir() == types.SendRecv {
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
			switch {
			case !f.Embedded():
				text = f.Name() + " "
			case link && !implicitFieldName(f):
				text = f.Name() + " = "
			}
			if link && text != "" && !f.Exported() && f.Pkg() != nil {
				text = qualify(f.Pkg()) + "." + text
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
		// RLocker and trace.NewTask expose private types through
		// interfaces. Print the original names for their replacements.
		if isSpecial(t, libModelPath, "rlocker") {
			return "sync.rlocker"
		}
		if isSpecial(t, libModelPath, "taskKey") {
			if link {
				return "runtime/trace.traceContextKey"
			}
			return "trace.traceContextKey"
		}
		if pkg := t.Obj().Pkg(); pkg != nil {
			name := qualify(pkg) + "." + p.runtimeIdentifier(t)
			if link && len(p.functions) > 0 {
				if n := typeinfo.LocalNumber(p.functions[0].Prog, t.Origin().Obj()); n != 0 {
					name += "·" + strconv.Itoa(n)
				}
			}
			return name
		}
		return p.runtimeIdentifier(t)
	}
	return t.String()
}

// Only suppress an embedded field name if the type already identifies it.
// An alias may rename a field without changing its type.
func implicitFieldName(f *types.Var) bool {
	t := types.Unalias(f.Type())
	if ptr, ok := t.(*types.Pointer); ok {
		t = types.Unalias(ptr.Elem())
	}
	n, ok := t.(*types.Named)
	return ok && n.TypeArgs().Len() == 0 && n.Obj().Id() == f.Id()
}

// The compiler escapes package paths in type arguments like objabi.PathToPrefix.
func linkPrefix(pkg *types.Package) string {
	path := pkg.Path()
	last := strings.LastIndexByte(path, '/')
	var b strings.Builder
	start := 0
	for i := 0; i < len(path); i++ {
		c := path[i]
		if c <= ' ' || c >= 0x7f || c == '"' || c == '%' || c == '.' && i > last {
			b.WriteString(path[start:i])
			fmt.Fprintf(&b, "%%%02x", c)
			start = i + 1
		}
	}
	if start == 0 {
		return path
	}
	b.WriteString(path[start:])
	return b.String()
}

// runtimeIdentifier returns the unqualified identifier stored in the
// runtime's type descriptor. Generic arguments use full package paths.
func (p *modelExecution) runtimeIdentifier(t *types.Named) string {
	name := t.Obj().Name()
	var implicit, explicit []string
	for _, arg := range typeinfo.ImplicitArgs(p.functions, t.Origin().Obj()) {
		implicit = append(implicit, p.writeType(arg, true))
	}
	for arg := range t.TypeArgs().Types() {
		explicit = append(explicit, p.writeType(arg, true))
	}
	if len(implicit) > 0 && len(explicit) > 0 {
		return name + "[" + strings.Join(implicit, ",") + ";" + strings.Join(explicit, ",") + "]"
	}
	if len(implicit)+len(explicit) > 0 {
		return name + "[" + strings.Join(append(implicit, explicit...), ",") + "]"
	}
	return name
}

// The concrete types of standard library errors are private. Obtain
// them from the constructors the model implements.
var (
	plainErrorType   = reflect.TypeOf(errors.New(""))
	wrappedErrorType = reflect.TypeOf(fmt.Errorf("%w", errors.New("")))
	joinedErrorType  = reflect.TypeOf(errors.Join(errors.New("")))
)

// builtinErrorType maps an unboxed error's modeled type to its Go type.
func (v *Executor) builtinErrorType(x int64) reflect.Type {
	switch v.dynamicType(x) {
	case stringError:
		return plainErrorType
	case wrapError:
		return wrappedErrorType
	case joinError:
		return joinedErrorType
	case contextDeadlineErr:
		return reflect.TypeOf(context.DeadlineExceeded)
	case osDeadlineErr:
		return reflect.TypeOf(os.ErrDeadlineExceeded)
	}
	panic(limitation("unsupported built-in error type"))
}

// dynamicTypeName returns the name the runtime prints for the dynamic type
// of a non-nil interface word.
func (v *Executor) dynamicTypeName(x int64) string {
	switch kindOf(x) {
	case wordSentinel:
		if g, _ := v.opaque(x); g != nil {
			panic(limitation(needsValue("a type name", g)))
		}
		fallthrough
	case wordError:
		return v.builtinErrorType(x).String()
	case wordBox:
		switch v.values[-stackBase-x][0] {
		case v.runtimeError:
			return "runtime.errorString"
		case v.plainError:
			return "runtime.plainError"
		case v.boundsError:
			return "runtime.boundsError"
		case v.unhashableError:
			return "maps.unhashableTypeError"
		}
	case wordContext:
		return contextNames[v.contextKind(x)]
	}
	return v.runtimeTypeName(v.dynamicType(x))
}

// assertionPackage mirrors the runtime's package path on a concrete
// type descriptor. An unnamed composite has no package just because its
// element has one. Pointers with methods and structs with unexported
// fields carry package information of their own.
func assertionPackage(t types.Type) string {
	var pkg *types.Package
	switch t := types.Unalias(t).(type) {
	case *types.Named:
		pkg = t.Obj().Pkg()
	case *types.Pointer:
		if types.NewMethodSet(t).Len() != 0 {
			return assertionPackage(t.Elem())
		}
	case *types.Struct:
		for f := range t.Fields() {
			if !f.Exported() {
				pkg = f.Pkg()
				break
			}
		}
	}
	if pkg == nil {
		return ""
	}
	return pkg.Path()
}

// assertionError formats a failed type assertion of x, with static
// interface type from, to the type to as Go does.
func (v *Executor) assertionError(from types.Type, x int64, to types.Type) assertionPanic {
	asserted := v.runtimeTypeName(to)
	if x == 0 {
		// The runtime does not pass on the static type here.
		static := "interface"
		if !types.IsInterface(to) {
			static = v.runtimeTypeName(from)
		} else {
			from = nil
		}
		return assertionPanic{from, nil, to, "interface conversion: " + static + " is nil, not " + asserted}
	}
	typ, concrete := v.dynamicType(x), v.dynamicTypeName(x)
	if iface, ok := to.Underlying().(*types.Interface); ok {
		missing, _ := types.MissingMethod(typ, iface, true)
		if missing != nil {
			return assertionPanic{nil, typ, to, "interface conversion: " + concrete + " is not " + asserted + ": missing method " + missing.Name()}
		}
	}
	text := "interface conversion: " + v.runtimeTypeName(from) + " is " + concrete + ", not " + asserted
	if concrete == asserted {
		if assertionPackage(typ) != assertionPackage(to) {
			text += " (types from different packages)"
		} else {
			text += " (types from different scopes)"
		}
	}
	return assertionPanic{from, typ, to, text}
}

// recoverable returns the text of a modeled panic that Go lets a deferred
// function recover, the dispatch table for the recovered value and the
// dynamic type name for an unhandled panic, even without a table.
func (a *analysis) recoverable(e any) (msg string, table int64, typ string, ok bool) {
	switch e := e.(type) {
	case *boundsPanic:
		return e.text, a.boundsError, "runtime.boundsError", true
	case unhashablePanic:
		return e.text, a.unhashableError, "maps.unhashableTypeError", true
	case plainPanic:
		return string(e), a.plainError, "runtime.plainError", true
	case assertionPanic:
		return e.text, a.assertionPanic, "*runtime.TypeAssertionError", true
	case runtimeError:
		return string(e), a.runtimeError, "runtime.errorString", true
	case libraryPanic:
		return string(e), a.panicString, "string", true
	}
	return "", 0, "", false
}
