package schedtest

import (
	"go/constant"
	"go/types"
	"strings"
	"syscall"

	"golang.org/x/tools/go/ssa"
)

// Error nodes have identity. Store the message, a signed child count
// (negative for Join, whose message is built from the children when read)
// and links to the underlying errors.
const errorTag int64 = -2 * stackBase

// newError allocates a distinct error node and uses a negative child count for
// errors.Join.
func (v *Executor) newError(msg int64, join bool, children []int64) int64 {
	n := int64(len(children))
	a := v.backingStore(2+n, errorStorage, nil)
	v.Store(a, msg)
	if join {
		n = -n
	}
	v.Store(a+1, n)
	for i, c := range children {
		v.Store(a+2+int64(i), c)
	}
	return errorTag - a
}

// isErrno reports whether the word boxes a syscall.Errno.
func (v *Executor) isErrno(x int64) bool {
	return kindOf(x) == wordBox && special(v.dynamicType(x)) == "syscall.Errno"
}

// errorText recovers the stored message or the text of a known sentinel.
func (v *Executor) errorText(x int64) string {
	switch x {
	case canceled:
		return "context canceled"
	case deadlineExceeded:
		return "context deadline exceeded"
	case osDeadlineExceeded:
		return "i/o timeout"
	case 0:
		panic("nil error")
	}
	if kindOf(x) == wordError {
		a := errorTag - x
		if n := v.Load(a + 1); n < 0 {
			// errors.Join reads the text when asked, as Go does.
			parts := make([]string, -n)
			for i := range parts {
				parts[i] = v.errorText(v.Load(a + 2 + int64(i)))
			}
			return strings.Join(parts, "\n")
		}
		return v.text[v.Load(a)]
	}
	if v.isErrno(x) {
		return syscall.Errno(v.values[-stackBase-x][1]).Error()
	}
	if text, ok := v.sentinelText[x]; ok {
		return text
	}
	for g, id := range v.sentinels {
		if id == x {
			if text, ok := sentinelText(g); ok {
				v.sentinelText[x] = text
				return text
			}
		}
	}
	panic(limitation("error text unavailable for opaque error"))
}

// errorLabel is errorText for failure messages. A configured sentinel
// whose text the model cannot compute prints as its configured name.
func (v *Executor) errorLabel(x int64) string {
	if _, ok := v.sentinelText[x]; !ok && kindOf(x) == wordSentinel {
		for g, id := range v.sentinels {
			if _, ok := sentinelText(g); id == x && !ok {
				return configName(v.program.root, g.Pkg.Pkg, g.Name())
			}
		}
	}
	return v.errorText(x)
}

// sentinelText finds the errors.New text stored in g by its package init.
func sentinelText(g *ssa.Global) (string, bool) {
	if g.Pkg.Pkg.Path() == "io" && g.Name() == "EOF" {
		return "EOF", true
	}
	if init := g.Pkg.Func("init"); init != nil {
		for _, b := range init.Blocks {
			for _, ins := range b.Instrs {
				if st, ok := ins.(*ssa.Store); ok && st.Addr == g {
					if c, ok := st.Val.(*ssa.Call); ok && intrinsic(c.Call.StaticCallee()) == "errors.New" {
						if str, ok := c.Call.Args[0].(*ssa.Const); ok {
							return constant.StringVal(str.Value), true
						}
					}
				}
			}
		}
	}
	return "", false
}

// errorMethod calls Error or Unwrap on an error the model represents
// itself.
func (v *Executor) errorMethod(x int64, name string) int64 {
	switch {
	case name == "Error":
		return v.str(v.errorText(x))
	case name == "Unwrap" && kindOf(x) == wordError && v.Load(errorTag-x+1) == 1:
		return v.Load(errorTag - x + 2)
	case (name == "Timeout" || name == "Temporary") && timeoutSentinel(x):
		// Both deadline errors report true for each.
		return boolWord(true)
	}
	panic(limitation("unsupported method " + name + " of a built-in error"))
}

// errorIs searches the wrapped error tree for the target identity. A custom
// error without Is or Unwrap matches only itself.
func (v *Executor) errorIs(err, target int64) bool {
	if err == target {
		return true
	}
	if err == 0 || target == 0 {
		return false
	}
	switch kindOf(err) {
	case wordError:
		a := errorTag - err
		n := v.Load(a + 1)
		for i := range max(n, -n) {
			if v.errorIs(v.Load(a+2+i), target) {
				return true
			}
		}
	case wordBox:
		if v.isErrno(err) && v.isErrno(target) {
			return false
		}
		if customUnwrap(v.dynamicType(err), "Is") {
			panic(limitation("custom error matching is unsupported"))
		}
	}
	return false
}

// customUnwrap reports whether a Go error type has a matching method the
// model cannot call.
func customUnwrap(t types.Type, match string) bool {
	methods := types.NewMethodSet(t)
	return methods.Lookup(nil, match) != nil || methods.Lookup(nil, "Unwrap") != nil
}

// combineErrors models errors.Join and the single-%w form of fmt.Errorf.
func (v *Executor) combineErrors(name string, args []ssa.Value) int64 {
	base, n, _, _ := v.slice(args[len(args)-1])
	if name == "fmt.Errorf" {
		format := v.text[v.eval(args[0])]
		before, after, ok := strings.Cut(format, "%w")
		if n != 1 || !ok || strings.Contains(before+after, "%") {
			panic(limitation("fmt.Errorf requires a single %w and no other verbs"))
		}
		x := v.Load(base)
		text := "%!w(<nil>)"
		if x != 0 {
			text = v.errorText(x)
		}
		msg := before + text + after
		return v.newError(v.str(msg), false, []int64{x})
	}
	var children []int64
	for i := range n {
		if x := v.Load(base + i); x != 0 {
			children = append(children, x)
		}
	}
	if len(children) == 0 {
		return 0
	}
	return v.newError(0, true, children)
}

// errorAs follows modeled error chains and assigns the first matching value.
func (v *Executor) errorAs(err, target int64) bool {
	if err == 0 {
		return false
	}
	if kindOf(target) != wordBox {
		panic("errors.As requires a pointer")
	}
	box := v.values[-stackBase-target]
	ptr, ok := v.tables[box[0]-1].typ.Underlying().(*types.Pointer)
	if !ok || box[1] == 0 {
		panic("errors.As requires a non-nil pointer")
	}
	t := ptr.Elem()
	if !types.IsInterface(t) && !types.Implements(t, stringError.(*types.Interface)) {
		panic("invalid errors.As target")
	}
	return v.as(err, box[1], t)
}

// as assigns err or the first error in its tree whose dynamic type is
// assignable to t.
func (v *Executor) as(err, dst int64, t types.Type) bool {
	if err == 0 {
		return false
	}
	typ := v.dynamicType(err)
	if types.AssignableTo(typ, t) {
		if types.IsInterface(t) {
			v.Store(dst, err)
		} else {
			v.write(dst, width(t), v.values[-stackBase-err][1])
		}
		return true
	}
	switch kindOf(err) {
	case wordError:
		a := errorTag - err
		n := v.Load(a + 1)
		for i := range max(n, -n) {
			if v.as(v.Load(a+2+i), dst, t) {
				return true
			}
		}
	case wordBox:
		if customUnwrap(typ, "As") {
			panic(limitation("custom error traversal is unsupported"))
		}
	}
	return false
}
