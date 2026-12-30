package schedtest

import (
	"errors"
	"go/constant"
	"go/token"
	"go/types"
	"io"
	"io/fs"
	"regexp"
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
	g, value := v.sentinelOf(x)
	if g == nil {
		panic(limitation("cannot call the Error method of " + v.dynamicType(x).String()))
	}
	if !value.hasText {
		panic(limitation("the model does not know the text of the sentinel " + g.String()))
	}
	return value.text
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
	// A join can contain user-defined errors. Label them as we do
	// direct arguments to Fatal, without running their Error methods.
	if !v.builtinError(x) {
		return "(" + v.dynamicType(x).String() + ")"
	}
	if g, value := v.sentinelOf(x); g != nil && !value.hasText {
		return configName(v.modelExecution.root, g.Pkg.Pkg, g.Name())
	}
	return v.leafText(x)
}

// sentinelOf returns the variable whose ID is the word x and what the model
// knows about its value. The variable is nil for any other word, which
// includes the deadline errors and context.Canceled.
func (v *Executor) sentinelOf(x int64) (*ssa.Global, sentinelValue) {
	if kindOf(x) == wordSentinel {
		for g, id := range v.sentinels {
			if id == x {
				return g, v.errorValues[g]
			}
		}
	}
	return nil, sentinelValue{}
}

// opaque is sentinelOf for a sentinel of a type that the model does not
// represent. Only its identity is modeled. Every question about the type
// or the methods of an error has to ask this first.
func (v *Executor) opaque(x int64) (*ssa.Global, sentinelValue) {
	if g, value := v.sentinelOf(x); g != nil && value.typ != stringError {
		return g, value
	}
	return nil, sentinelValue{}
}

// opaqueHolds reports whether the value of an opaque sentinel can be
// asserted to t. Its Error method and a type that differs decide that.
func (v *Executor) opaqueHolds(x int64, t types.Type) bool {
	g, value := v.opaque(x)
	iface, ok := t.Underlying().(*types.Interface)
	switch {
	case ok && types.Implements(stringError, iface):
		return true
	case !ok && !types.Implements(t, stringError.(*types.Interface)):
		return false
	case value.typ != nil && !types.AssignableTo(value.typ, t):
		return false
	}
	panic(limitation(needsValue("an assertion to "+t.String(), g)))
}

// valueType is dynamicType for a comparison of types. It also gives the
// type of an opaque sentinel if its declaration tells it.
func (v *Executor) valueType(x int64) types.Type {
	if g, value := v.opaque(x); g != nil && value.typ != nil {
		return value.typ
	}
	return v.dynamicType(x)
}

// sameValueType reports whether two non-nil interface words have one dynamic type.
func (v *Executor) sameValueType(x, y int64) bool {
	return x == y || types.Identical(v.valueType(x), v.valueType(y))
}

// equalSentinels compares two non-nil words, at least one of them a
// sentinel. Two variables can hold the same error, and comparing an
// error with itself can panic or give false.
func (v *Executor) equalSentinels(x, y int64) bool {
	if x == y {
		g, value := v.opaque(x)
		if g == nil || value.constant != nil {
			return true
		}
		// Interface fields can hide slices. Floats can hold NaNs.
		// Both need the value, even if the outer type is comparable.
		if value.typ == nil || !types.Comparable(value.typ) || needsGoEquality(value.typ) {
			panic(limitation(needsValue("self-comparison", g)))
		}
		return true
	}
	a, b := v.errorOrigin(x), v.errorOrigin(y)
	switch {
	case a.typ != nil && b.typ != nil && !types.Identical(a.typ, b.typ):
		return false
	case a.constant != nil && b.constant != nil:
		return constant.Compare(a.constant, token.EQL, b.constant)
	case a.created || b.created:
		return false
	case a.typ != nil && b.typ != nil && a.fresh && b.fresh:
		return false
	}
	names := make([]string, 0, 2)
	for _, o := range []errorOrigin{a, b} {
		if o.root != nil {
			names = append(names, o.root.String())
		}
	}
	panic(limitation("the model does not know whether " + strings.Join(names, " and ") + " equals the value it is compared with (initialize one variable from the other, or both with errors.New)"))
}

// errorOrigin tells where the value of an interface word comes from.
type errorOrigin struct {
	sentinelValue
	created bool // by the scenario, so no error variable starts with it
}

func (v *Executor) errorOrigin(x int64) errorOrigin {
	if g, value := v.sentinelOf(x); g != nil {
		value.root = g
		return errorOrigin{sentinelValue: value}
	}
	o := errorOrigin{sentinelValue: sentinelValue{typ: v.dynamicType(x)}}
	switch kindOf(x) {
	case wordSentinel:
		o.fresh = true // a context or deadline error
	case wordError, wordContext:
		o.created = true
	case wordBox:
		if ptr, ok := o.typ.Underlying().(*types.Pointer); ok && gcSizes.Sizeof(ptr.Elem()) > 0 {
			o.created = !v.globalAddress(v.values[-stackBase-x][1])
		}
	}
	return o
}

// globalAddress reports whether addr is nil or points into a package
// variable.
func (v *Executor) globalAddress(addr int64) bool {
	for g, base := range v.receivers {
		if addr >= base && addr < base+width(g.Type().(*types.Pointer).Elem()) {
			return true
		}
	}
	return addr == 0
}

// needsValue explains why the model cannot answer a question about g.
func needsValue(question string, g *ssa.Global) string {
	return question + " depends on the value of the sentinel " + g.String() + ", which the model does not know"
}

// A declaration can prove that an error is non-nil without telling its
// dynamic type. In particular a helper can return several boxed types.
type sentinelPresence uint8

const (
	unknownPresence sentinelPresence = iota
	nilSentinel
	nonNilSentinel
)

// sentinelValue is what the source of an error variable tells about its
// value at the start of a scenario.
type sentinelValue struct {
	// typ is nil if unknown, and stringError for the unexported type that
	// errors.New returns.
	typ      types.Type
	presence sentinelPresence // when typ is unknown
	text     string
	hasText  bool
	// root is the variable that the declaration copies, directly or through
	// others, or the variable itself.
	root *ssa.Global
	// fresh marks a pointer to memory that only the declaration of root
	// allocates, and constant holds a constant value.
	fresh    bool
	constant constant.Value
}

// sentinelValue finds the value that the declaration of g stores.
func (a *analysis) sentinelValue(g *ssa.Global) sentinelValue {
	if value, ok := a.errorValues[g]; ok {
		return value
	}
	value := sentinelValue{root: g}
	if !a.reassigned(g) {
		if host := hostSentinels[g.Pkg.Pkg.Path()+"."+g.Name()]; host != nil {
			value = sentinelValue{typ: stringError, text: host.Error(), hasText: true, root: g, fresh: true}
		} else {
			x := a.declaration(g)
			value = declaredValue(x)
			if init := g.Pkg.Func("init"); x == nil && init != nil && len(init.Blocks) > 0 && preset(g) == "" {
				// There is no store in a visible initializer.
				value.presence = nilSentinel
			}
			value.root = g
			if load, ok := x.(*ssa.UnOp); ok && load.Op == token.MUL {
				// A variable that changes later can have had another value.
				if other, ok := load.X.(*ssa.Global); ok && types.Identical(load.Type(), errorType) {
					other.Pkg.Build()
					if !a.reassigned(other) {
						value = a.sentinelValue(other)
					}
				}
			}
		}
	}
	if a.errorValues == nil {
		a.errorValues = map[*ssa.Global]sentinelValue{}
	}
	a.errorValues[g] = value
	return value
}

// declaration returns the value that the declaration of g gives it, or nil.
func (a *analysis) declaration(g *ssa.Global) ssa.Value {
	for _, ins := range a.scope(g.Pkg).uses[g][g.Pkg.Func("init")] {
		if store, ok := ins.(*ssa.Store); ok && store.Addr == g {
			return store.Val
		}
	}
	return nil
}

// wrapVerb finds a %w with any flags, width, precision or index.
var wrapVerb = regexp.MustCompile(`%[^a-zA-Z%]*w`)

func declaredValue(x ssa.Value) sentinelValue {
	if nilConst(x) {
		return sentinelValue{presence: nilSentinel}
	}
	switch x := x.(type) {
	case *ssa.MakeInterface:
		value := sentinelValue{typ: x.X.Type()}
		switch x := x.X.(type) {
		case *ssa.Const:
			value.constant = x.Value
		case *ssa.Alloc:
			// Pointers to variables without a size can be equal.
			value.fresh = gcSizes.Sizeof(x.Type().(*types.Pointer).Elem()) > 0
		}
		return value
	case *ssa.Call:
		fn := x.Call.StaticCallee()
		if fn == nil {
			break
		}
		if fn.Pkg == nil {
			return sentinelValue{presence: returnedError(fn)}
		}
		format, constant := constantText(x.Call.Args)
		switch fn.Pkg.Pkg.Path() + "." + fn.Name() {
		case "errors.New":
			return sentinelValue{typ: stringError, text: format, hasText: constant, fresh: true}
		case "fmt.Errorf":
			// Errorf calls errors.New if there is nothing to wrap.
			if constant && !wrapVerb.MatchString(format) {
				// Even a literal without verbs gets an EXTRA diagnostic
				// when the variadic slice contains arguments.
				literal := !strings.Contains(format, "%") && nilConst(x.Call.Args[1])
				return sentinelValue{typ: stringError, text: format, hasText: literal, fresh: true}
			}
			return sentinelValue{presence: nonNilSentinel}
		}
		return sentinelValue{presence: returnedError(fn)}
	}
	return sentinelValue{}
}

// returnedError recognizes helpers whose exits all return nil, or all
// put concrete values in the error interface. A typed nil also puts a
// concrete type in the interface.
func returnedError(fn *ssa.Function) sentinelPresence {
	buildPackage(fn)
	var result sentinelPresence
	for _, block := range fn.Blocks {
		ret, ok := block.Instrs[len(block.Instrs)-1].(*ssa.Return)
		if !ok {
			continue
		}
		var current sentinelPresence
		if nilConst(ret.Results[0]) {
			current = nilSentinel
		} else if _, ok := ret.Results[0].(*ssa.MakeInterface); ok {
			current = nonNilSentinel
		} else {
			return unknownPresence
		}
		if result != unknownPresence && result != current {
			return unknownPresence
		}
		result = current
	}
	return result
}

// constantText returns the first argument if it is a constant.
func constantText(args []ssa.Value) (string, bool) {
	if len(args) > 0 {
		if c, ok := args[0].(*ssa.Const); ok && c.Value != nil && c.Value.Kind() == constant.String {
			return constant.StringVal(c.Value), true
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
	if types.Comparable(v.valueType(target)) && v.equalWords(err, target) {
		return true
	}
	return v.isErrno(err) && !v.customError(err) && v.errnoIs(v.values[-stackBase-err][1], target)
}

// errnoIs calls syscall.Errno.Is with the host counterpart of a sentinel.
func (v *Executor) errnoIs(code, target int64) bool {
	if kindOf(target) != wordSentinel {
		return false
	}
	g, value := v.sentinelOf(target)
	if g == nil {
		return false
	}
	if host, ok := hostSentinels[g.Pkg.Pkg.Path()+"."+g.Name()]; ok && value.typ != nil {
		return syscall.Errno(code).Is(host)
	}
	if value.typ == nil {
		// The sentinel can be another name for one of these.
		panic(limitation(needsValue("errors.Is of a syscall.Errno", g)))
	}
	return false
}

// hostSentinels keeps the identity and text of errors from packages
// whose initializers the model does not load.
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
	if g, _ := v.opaque(err); g != nil {
		if !v.opaqueHolds(err, t) {
			return false
		}
	} else if !types.AssignableTo(v.dynamicType(err), t) {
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
	g, value := v.opaque(err)
	switch {
	case g != nil && (value.typ == nil || hasErrorHooks(value.typ)):
		panic(limitation(needsValue("an Is, As or Unwrap method", g)))
	case kindOf(err) != wordBox:
		return false
	}
	if v.isErrno(err) {
		// Is is the only hook on Errno. Its table entry is nil unless
		// the scenario supplied a replacement.
		return v.tables[v.values[-stackBase-err][0]-1].methods["Is"] != nil
	}
	return hasErrorHooks(v.dynamicType(err))
}

func hasErrorHooks(t types.Type) bool {
	methods := types.NewMethodSet(t)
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
