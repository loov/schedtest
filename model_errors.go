package schedtest

import (
	"errors"
	"go/constant"
	"go/types"
	"io"
	"io/fs"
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

// errorText renders a built-in error for fmt. As with a custom Error
// method, a panic that fmt would catch is a model limitation.
func (v *Executor) errorText(x int64) string {
	text, ok := v.readErrorText(x, v.leafText)
	if !ok {
		panic(limitation(formatPanic))
	}
	return text
}

// readErrorText reports false if Error would panic on a nil child.
// Read joined errors when asked, since Unwrap can change
// their children. Write all leaves to one buffer to avoid copying the
// entire message at every level of a deep join.
func (v *Executor) readErrorText(x int64, leaf func(int64) string) (string, bool) {
	if v.joinSize(x) == 0 {
		return leaf(x), true
	}
	var b strings.Builder
	if !v.writeError(&b, x, make(map[int64]bool), leaf) {
		return "", false
	}
	return b.String(), true
}

func (v *Executor) joinSize(x int64) int64 {
	if kindOf(x) == wordError {
		return max(0, -v.Load(errorTag-x+1))
	}
	return 0
}

// customJoin reports whether reading this join can run a replacement
// Error method. Unwrap exposes the children, so their types can change.
func (v *Executor) customJoin(x int64) bool {
	return kindOf(x) == wordError && v.errorModels["errors.JoinText"] != nil && v.joinSize(x) > 0
}

// Unwrap exposes a join's children as a writable slice. Reading one
// through Error, Is or As counts as a read of that same shared memory.
func (v *Executor) errorChild(addr int64, joined bool) int64 {
	if joined && v.sharedMemory {
		v.act()
	}
	return v.Load(addr)
}

func (v *Executor) writeError(b *strings.Builder, x int64, active map[int64]bool, leaf func(int64) string) bool {
	n := v.joinSize(x)
	if n == 0 {
		text := leaf(x)
		checkText("errors.Join", int64(b.Len())+int64(len(text)))
		b.WriteString(text)
		return true
	}
	if active[x] {
		panic(limitation("cycle in joined errors"))
	}
	active[x] = true
	for i := range n {
		if i > 0 {
			checkText("errors.Join", int64(b.Len())+1)
			b.WriteByte('\n')
		}
		child := v.errorChild(errorTag-x+2+i, true)
		if child == 0 || !v.writeError(b, child, active, leaf) {
			return false
		}
	}
	delete(active, x)
	return true
}

// leafText recovers the stored message or the text of a known sentinel.
func (v *Executor) leafText(x int64) string {
	switch x {
	case canceled:
		return "context canceled"
	case deadlineExceeded:
		return "context deadline exceeded"
	case osDeadlineExceeded:
		return "i/o timeout"
	case 0:
		panic(limitation("internal error: text of a nil error"))
	}
	if kindOf(x) == wordError {
		return v.text[v.Load(errorTag-x)]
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
	if text, ok := v.readErrorText(x, v.leafLabel); ok {
		return text
	}
	return v.dynamicTypeName(x)
}

func (v *Executor) leafLabel(x int64) string {
	if _, ok := v.sentinelText[x]; !ok && kindOf(x) == wordSentinel {
		for g, id := range v.sentinels {
			if id != x {
				continue
			}
			if _, ok := sentinelText(g); !ok {
				return configName(v.program.root, g.Pkg.Pkg, g.Name())
			}
		}
	}
	return v.leafText(x)
}

// sentinelText finds the errors.New text stored in g by its package init.
func sentinelText(g *ssa.Global) (string, bool) {
	if host := hostSentinels[g.Pkg.Pkg.Path()+"."+g.Name()]; host != nil {
		return host.Error(), true
	}
	if init := g.Pkg.Func("init"); init != nil {
		for _, b := range init.Blocks {
			for _, ins := range b.Instrs {
				if st, ok := ins.(*ssa.Store); ok && st.Addr == g {
					if c, ok := st.Val.(*ssa.Call); ok && intrinsicOf(c.Call.StaticCallee()).is("errors.New") {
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
		text, ok := v.readErrorText(x, v.leafText)
		if !ok {
			if formatsErrors(v.t.top().fn) {
				panic(limitation(formatPanic))
			}
			panic(nilDereference)
		}
		return v.str(text)
	case name == "Unwrap" && kindOf(x) == wordError:
		a := errorTag - x
		if n := v.Load(a + 1); n == 1 {
			return v.Load(a + 2)
		} else if n < 0 {
			// Join exposes the slice it uses for subsequent matches and Error calls.
			return v.pack(a+2, -n, -n)
		}
	case (name == "Timeout" || name == "Temporary") && timeoutSentinel(x):
		// Both deadline errors report true for each.
		return boolWord(true)
	}
	panic(limitation("unsupported method " + name + " of a built-in error"))
}

// walkErrors visits a built-in error graph in preorder. Join can point to
// the same subtree more than once. Only these side-effect-free searches
// can skip a repeated subtree. Stop at the first user method that needs
// the Go copy. A match can leave even a cycle in a later child unseen.
func (v *Executor) walkErrors(root int64, match func(int64) bool) (found, custom bool) {
	seen := make(map[int64]bool)
	var walk func(int64) bool
	walk = func(err int64) bool {
		if err == 0 {
			return false
		}
		if match(err) {
			return true
		}
		if v.customError(err) {
			custom = true
			return true
		}
		if kindOf(err) != wordError {
			return false
		}
		if done, ok := seen[err]; ok {
			if !done {
				panic(limitation("cycle in joined errors"))
			}
			return false
		}
		seen[err] = false
		a := errorTag - err
		n := v.Load(a + 1)
		for i := range max(n, -n) {
			if walk(v.errorChild(a+2+i, n < 0)) {
				return true
			}
		}
		seen[err] = true
		return false
	}
	found = walk(root)
	return found, custom
}

// sameError reports whether errors.Is stops at err: when it equals a
// target of a comparable type, or when it is a syscall.Errno whose Is
// method accepts the target.
func (v *Executor) sameError(err, target int64) bool {
	if types.Comparable(v.dynamicType(target)) && v.equalWords(err, target) {
		return true
	}
	return v.isErrno(err) && !v.customError(err) && v.errnoIs(v.values[-stackBase-err][1], target)
}

// errnoIs calls syscall.Errno.Is with the host counterpart of a sentinel.
func (v *Executor) errnoIs(code, target int64) bool {
	if kindOf(target) != wordSentinel {
		return false
	}
	for g, id := range v.sentinels {
		if id != target {
			continue
		}
		if host, ok := hostSentinels[g.Pkg.Pkg.Path()+"."+g.Name()]; ok {
			return syscall.Errno(code).Is(host)
		}
		if _, ok := sentinelText(g); !ok {
			// The sentinel can be another name for one of these.
			panic(limitation("errors.Is of a syscall.Errno and " + g.String() + ", whose value the model does not know"))
		}
	}
	return false
}

// hostSentinels keeps the identity and text of errors from packages
// whose initializers the interpreter does not load.
var hostSentinels = map[string]error{
	"io.EOF":                io.EOF,
	"io.ErrUnexpectedEOF":   io.ErrUnexpectedEOF,
	"io.ErrShortWrite":      io.ErrShortWrite,
	"io.ErrShortBuffer":     io.ErrShortBuffer,
	"io.ErrClosedPipe":      io.ErrClosedPipe,
	"io.ErrNoProgress":      io.ErrNoProgress,
	"errors.ErrUnsupported": errors.ErrUnsupported,
	"os.ErrInvalid":         fs.ErrInvalid,
	"os.ErrClosed":          fs.ErrClosed,
	"io/fs.SkipDir":         fs.SkipDir,
	"io/fs.SkipAll":         fs.SkipAll,
	"io/fs.ErrInvalid":      fs.ErrInvalid,
	"io/fs.ErrClosed":       fs.ErrClosed,
	"os.ErrPermission":      fs.ErrPermission,
	"os.ErrExist":           fs.ErrExist,
	"os.ErrNotExist":        fs.ErrNotExist,
	"io/fs.ErrPermission":   fs.ErrPermission,
	"io/fs.ErrExist":        fs.ErrExist,
	"io/fs.ErrNotExist":     fs.ErrNotExist,
}

// joinErrors models errors.Join.
func (v *Executor) joinErrors(args []ssa.Value) int64 {
	base, n, _, _ := v.slice(args[len(args)-1])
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

// asTarget checks an errors.As target and returns the address it points
// to and the type of that variable.
func (v *Executor) asTarget(target int64) (int64, types.Type) {
	if target == 0 {
		panic(libraryPanic("errors: target cannot be nil"))
	}
	if kindOf(target) != wordBox {
		panic(libraryPanic("errors: target must be a non-nil pointer"))
	}
	box := v.values[-stackBase-target]
	ptr, ok := v.tables[box[0]-1].typ.Underlying().(*types.Pointer)
	if !ok || box[1] == 0 {
		panic(libraryPanic("errors: target must be a non-nil pointer"))
	}
	t := ptr.Elem()
	if !types.IsInterface(t) && !types.Implements(t, stringError.(*types.Interface)) {
		panic(libraryPanic("errors: *target must be interface or implement error"))
	}
	return box[1], t
}

// asBuiltin lets As and AsType share the search of built-in errors.
func (v *Executor) asBuiltin(err, target int64) (found, custom bool) {
	if err == 0 {
		return false, false
	}
	dst, t := v.asTarget(target)
	return v.walkErrors(err, func(x int64) bool { return v.assignError(x, dst, t) })
}

// assignError stores err at dst when its dynamic type is assignable to t.
// With SharedMemory that is a store like any other, unless dst is a local
// of the actor.
func (v *Executor) assignError(err, dst int64, t types.Type) bool {
	if !types.AssignableTo(v.dynamicType(err), t) {
		return false
	}
	if v.sharedMemory && dst < stackBase {
		v.act()
	}
	if types.IsInterface(t) {
		v.Store(dst, err)
	} else {
		v.write(dst, width(t), v.values[-stackBase-err][1])
	}
	return true
}

// customError reports whether err itself may need a call to a user method.
func (v *Executor) customError(err int64) bool {
	if kindOf(err) != wordBox {
		return false
	}
	if v.isErrno(err) {
		// Is is the only hook on Errno. Its table entry is nil unless
		// the scenario supplied a replacement.
		return v.tables[v.values[-stackBase-err][0]-1].methods["Is"] != nil
	}
	methods := types.NewMethodSet(v.dynamicType(err))
	for _, name := range []string{"Is", "As", "Unwrap"} {
		if methods.Lookup(nil, name) != nil {
			return true
		}
	}
	return false
}

// errorChildren returns the errors that a built-in error wraps as a
// []error slice, packed with whether err is built in.
func (v *Executor) errorChildren(err int64) int64 {
	if !v.builtinError(err) || v.customError(err) {
		return v.pack(0, 0)
	}
	if kindOf(err) != wordError {
		return v.pack(0, 1)
	}
	a := errorTag - err
	n := v.Load(a + 1)
	n = max(n, -n)
	if n == 0 {
		return v.pack(0, 1)
	}
	// A custom Is or As can change the next child through Unwrap.
	return v.pack(v.pack(a+2, n, n), 1)
}
