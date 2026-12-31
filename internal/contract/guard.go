package contract

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"maps"
	"slices"

	"github.com/loov/schedtest/internal/gosource"
	"golang.org/x/tools/go/types/typeutil"
)

// firstUnlock returns the first matching release or, failing that, a
// call that might release a lock. A nil filter accepts every release.
func (c *Rewriter) firstUnlock(body *ast.BlockStmt, accept func(*ast.SelectorExpr) bool) ast.Expr {
	var unlock ast.Expr
	f := newFuncs(c, body)
	f.unlockCalls(body, func(sel *ast.SelectorExpr) {
		if unlock == nil && (accept == nil || accept(sel)) {
			unlock = sel
		}
	})
	if unlock != nil {
		return unlock
	}
	return f.unknown
}

// packageUnlock locates a release of a lock that a package variable holds.
// Such a lock can guard other package variables.
func (c *Rewriter) packageUnlock(body *ast.BlockStmt) ast.Expr {
	if !c.packageHolds(isLock) {
		return nil
	}
	return c.firstUnlock(body, c.packageLock)
}

// isLock reports whether a variable of type t is a lock itself, not only a
// value that holds one.
func isLock(t types.Type) bool {
	if syncType(t) == "sync.Cond" {
		return true
	}
	for _, name := range []string{"Unlock", "RUnlock"} {
		if m, _, _ := types.LookupFieldOrMethod(t, true, nil, name); m != nil && lockSignature(m) {
			return true
		}
	}
	return false
}

// packageLock reports whether the receiver of an unlock can lead back to
// a package variable. A lock from outside the package can, and so can an
// object from there if a package variable can hold one of its type.
func (c *Rewriter) packageLock(sel *ast.SelectorExpr) bool {
	s := c.info.Selections[sel]
	direct := s == nil || len(s.Index()) == 1
	found := false
	type step struct {
		x ast.Expr
		t types.Type
	}
	seen := map[step]bool{}
	// t is the type of the object to look for. A container such as a
	// sync.Map keeps it as an any.
	var visit func(x ast.Expr, t types.Type)
	visit = func(x ast.Expr, t types.Type) {
		x = ast.Unparen(x)
		if own := c.info.TypeOf(x); t == nil || own != nil && !types.IsInterface(own) {
			t = own
		}
		if found || seen[step{x, t}] {
			return
		}
		seen[step{x, t}] = true
		if c.packageVar(c.info, x) != nil || t != nil && c.fromOutside(x) && c.heldType(t) {
			found = true
			return
		}
		switch e := x.(type) {
		case *ast.SelectorExpr:
			if s := c.info.Selections[e]; s != nil && s.Kind() == types.FieldVal {
				if t := c.info.TypeOf(e); t != nil && !storedReference(t) {
					direct = false
				}
				visit(e.X, nil)
			}
		case *ast.StarExpr:
			visit(e.X, nil)
		case *ast.IndexExpr:
			visit(e.X, nil)
		case *ast.UnaryExpr:
			visit(e.X, nil)
		}
		if t != nil && storedReference(t) {
			c.traceValues(search{
				copies: true, // look through &x
				found:  func(source ast.Expr, _ int) { visit(source, t) },
				// A container such as atomic.Pointer or sync.Map returns
				// what the program stored there.
				made: func(call *ast.CallExpr) {
					if c.heldType(t) {
						found = true
						return
					}
					for _, o := range c.opaqueCalls(call) {
						if o.fn == nil {
							visit(o.target, nil)
						}
						for _, b := range append(c.receivers(&o), o.args...) {
							visit(b.x, nil)
						}
					}
				},
				unbound: func() {
					if direct {
						found = true
					}
				},
			}, single(x))
		}
	}
	if s != nil && s.Kind() == types.MethodExpr {
		receivers := c.unlockReceivers[sel]
		if len(receivers) == 0 {
			return true // an opaque caller can supply a package lock
		}
		for _, b := range receivers {
			if addr, ok := ast.Unparen(b.x).(*ast.UnaryExpr); ok && addr.Op == token.AND {
				// (*sync.Mutex).Unlock(&m) has the same receiver as m.Unlock().
				visit(addr.X, nil)
			} else {
				visit(b.x, c.bindingType(b))
			}
		}
	} else {
		visit(sel.X, nil)
	}
	return found
}

// packageVar returns the variable of this package that x names, or nil.
func (c *Rewriter) packageVar(info *types.Info, x ast.Expr) *types.Var {
	id, ok := x.(*ast.Ident)
	if !ok {
		return nil
	}
	v, ok := info.Uses[id].(*types.Var)
	if !ok || v.IsField() || c.pkg == nil || v.Parent() != c.pkg.Scope() {
		return nil
	}
	return v
}

// unguarded rejects an ensures of a function that releases a lock when
// the condition reads a field that a lock guards. The check runs after
// the release, so another actor may be in the middle of changing the
// field. A function that never unlocks, such as a helper whose caller
// holds the lock, keeps it held across the check.
func (c *Rewriter) unguarded(fn *ast.FuncDecl, cm *ast.Comment, t *typed, unlock ast.Expr) error {
	if unlock == nil && !c.exhausted() {
		return nil
	}
	if c.guarded == nil {
		c.guarded = c.guardedFields()
	}
	if c.exhausted() {
		// Without the writes, any field next to a lock may be guarded.
		c.guarded = &guardedWrites{}
	}
	views := c.views.with(t.info)
	find := func(variables bool) ast.Expr {
		read := c.guardedRead(t.checked, t, views, variables)
		for pos, state := range t.states {
			// Inspecting a lock in place does not copy it. A pointer
			// receiver can still read a reassigned pointer.
			_, direct := ast.Unparen(state.recv).(*ast.Ident)
			if t.entry[pos] || direct && !state.pointer {
				continue
			}
			if x := c.guardedRead(state.recv, t, views, variables); x != nil && (read == nil || x.Pos() < read.Pos()) {
				read = x
			}
		}
		return read
	}
	read := find(false)
	if read == nil {
		if read = find(true); read != nil && !c.exhausted() {
			// The search for the unlock can reach the limit as well.
			if unlock = c.packageUnlock(fn.Body); unlock == nil && !c.exhausted() {
				return nil
			}
		}
	}
	if read != nil && c.exhausted() {
		limit := "too many assignments"
		if c.deep {
			limit = "too many nested selections"
		}
		return fmt.Errorf("%s: ensures reads %s, and the package has %s to tell whether a lock guards it after %s; check it with an assert inside the critical section or an invariant", c.fs.Position(cm.Slash), types.ExprString(read), limit, fn.Name.Name)
	}
	if read != nil {
		what := "may unlock"
		if sel, ok := unlock.(*ast.SelectorExpr); ok && c.unlocks(sel) {
			what = "unlocks"
		}
		return fmt.Errorf("%s: ensures reads %s after %s %s at %s, and a lock guards it; check it with an assert inside the critical section or an invariant", c.fs.Position(cm.Slash), types.ExprString(read), fn.Name.Name, what, c.fs.Position(unlock.Pos()))
	}
	return nil
}

// A method expression loads its receiver only when called.
// Follow aliases within the contract, including closure arguments.
func (c *Rewriter) calledMethods(x ast.Expr, info *types.Info) map[*ast.SelectorExpr]bool {
	for _, sel := range info.Selections {
		if sel.Kind() != types.MethodExpr {
			continue
		}
		// Contract bindings are local, but the analysis limit is per package.
		scope := &Rewriter{info: info, pkg: c.pkg}
		scope.work, scope.deep = c.work, c.deep
		local := bindFuncs(scope, nil, x)
		called := make(map[*ast.SelectorExpr]bool)
		record := func(target ast.Expr, _ int) {
			if s, ok := target.(*ast.SelectorExpr); ok {
				called[s] = true
			}
		}
		for n := range ast.Preorder(x) {
			if call, ok := n.(*ast.CallExpr); ok && !info.Types[call.Fun].IsType() {
				local.sources(call.Fun, true, func(target ast.Expr, _ int) {
					record(target, 0)
					if op := local.collectionTarget(target); op != otherOp {
						args := local.assigned(call.Args)
						for i, arg := range args {
							if op.invokes(i, len(args)) {
								local.sourceValues(arg, true, record)
							}
						}
					}
				})
			}
		}
		c.work, c.deep = local.work, local.deep
		if c.exhausted() {
			// A partial search cannot rule out any method call.
			for x, sel := range info.Selections {
				if sel.Kind() == types.MethodExpr {
					called[x] = true
				}
			}
		}
		return called
	}
	return nil
}

// guardedRead finds a read of a field that a lock guards in x, or also
// one of a package variable that some function writes.
func (c *Rewriter) guardedRead(x ast.Expr, t *typed, views fieldViews, variables bool) ast.Expr {
	info := t.info
	called := c.calledMethods(x, info)
	var read ast.Expr
	part := map[ast.Expr]bool{} // a longer expression selects part of this value
	reads := map[ast.Expr]access{}
	header := func(x ast.Expr) {
		x = ast.Unparen(x)
		if t := info.TypeOf(x); t != nil && sharesStorage(t) {
			reads[x] = access{header: true}
		}
	}
	indirect := func(x ast.Expr) bool {
		switch x.(type) {
		case *ast.StarExpr, *ast.IndexExpr:
			return true
		}
		return false
	}
	base := func(x ast.Expr) {
		if x = ast.Unparen(x); indirect(x) {
			part[x] = true
		}
	}
	ast.Inspect(x, func(n ast.Node) bool {
		if read != nil {
			return false
		}
		switch e := n.(type) {
		case *ast.RangeStmt:
			// A range variable copies the element before any use of
			// the variable, even when assigned to an interface.
			rangeBindings(e, info.TypeOf(e.X), func(dst ast.Expr, value binding) {
				if id, ok := ast.Unparen(dst).(*ast.Ident); dst == nil || ok && id.Name == "_" {
					return
				}
				if c.guarded.aggregate(value.element, views) {
					read = e.X
				}
			})
		case *ast.ParenExpr:
			return t.olds[e.Rparen] == nil
		case *ast.CallExpr:
			if x := atomicMemory(info, e); x != nil {
				how := access{pointee: true}
				if addr, ok := x.(*ast.UnaryExpr); ok && addr.Op == token.AND {
					how = access{atomic: true}
					x = ast.Unparen(addr.X)
				}
				for {
					index, ok := x.(*ast.IndexExpr)
					if !ok {
						break
					}
					x = ast.Unparen(index.X)
				}
				reads[x] = how
			}
			switch typeutil.Callee(info, e) {
			case types.Universe.Lookup("len"), types.Universe.Lookup("cap"):
				if _, ok := info.TypeOf(e.Args[0]).Underlying().(*types.Slice); ok {
					header(e.Args[0])
				}
			}
		case *ast.BinaryExpr:
			header(e.X)
			header(e.Y)
		case *ast.UnaryExpr:
			if e.Op == token.AND {
				base(e.X)
			}
		case *ast.SelectorExpr:
			base(e.X)
		case *ast.SliceExpr:
			base(e.X)
		case *ast.IndexExpr:
			base(e.X)
		}
		if e, ok := n.(ast.Expr); ok && indirect(e) && !part[e] && info.Types[e].IsValue() && c.guarded.aggregate(info.TypeOf(e), views) {
			read = e
			return false
		}
		if id, ok := n.(*ast.Ident); ok && variables && !part[id] && !t.entry[id.Pos()] {
			if v := c.packageVar(info, id); v != nil && c.guarded.overlaps([]*types.Var{v}, views, reads[id]) {
				read = id
				return false
			}
		}
		sel, ok := n.(*ast.SelectorExpr)
		if !ok || part[sel] || t.entry[sel.Sel.Pos()] {
			return true
		}
		s := info.Selections[sel]
		if s == nil || s.Kind() == types.MethodExpr && !called[sel] {
			return true
		}
		// Taking a value method on a pointer or indexed element
		// implicitly copies the receiver, even before a method call.
		// Indirect includes pointers reached through embedded fields.
		if s.Kind() != types.FieldVal && (s.Indirect() || indirect(ast.Unparen(sel.X))) {
			if c.guarded.aggregate(s.Obj().(*types.Func).Signature().Recv().Type(), views) {
				read = sel
				return false
			}
		}
		if s.Kind() == types.FieldVal {
			// Follow the same field and element paths as writes. A
			// pointer or map leads to a separate read on the way.
			for x := sel.X; x != nil && holdsParts(info.TypeOf(x)); {
				switch e := x.(type) {
				case *ast.ParenExpr:
					if t.olds[e.Rparen] != nil {
						return true // saved value, but an index may still read live fields
					}
					x = e.X
				case *ast.IndexExpr:
					x = e.X
				case *ast.SliceExpr:
					x = e.X
				case *ast.SelectorExpr:
					part[e] = true
					x = e.X
				case *ast.Ident:
					part[e] = true
					x = nil
				default:
					x = nil
				}
			}
		}
		// The first path is the field, the others lead to it.
		for i, path := range c.readPaths(info, sel) {
			if !path[0].IsField() && !variables {
				continue
			}
			how := reads[sel]
			if i > 0 {
				how = access{} // the field also leads to other memory
			}
			if c.guarded.overlaps(path, views, how) {
				read = sel
				return false
			}
		}
		return true
	})
	return read
}

// Copying a whole value reads its inline fields even if no selector
// names them. A pointer or slice inside it only copies a reference.
func (w *guardedWrites) aggregate(t types.Type, views fieldViews) bool {
	switch u := t.Underlying().(type) {
	case *types.Array:
		return u.Len() > 0 && w.aggregate(u.Elem(), views)
	case *types.Struct:
		for f := range u.Fields() {
			path := []*types.Var{f.Origin()}
			if w.overlaps(path, views, access{}) || w.aggregate(f.Type(), views) {
				return true
			}
		}
	}
	return false
}

// fieldWrites indexes writes by the fields leading to them. A nil
// subtree means a write to the entire field, including all its parts.
type fieldWrites map[*types.Var]fieldWrites

func (w fieldWrites) add(path []*types.Var) {
	for i, field := range path {
		if i == len(path)-1 {
			w[field] = nil
			return
		}
		next, ok := w[field]
		if !ok {
			next = fieldWrites{}
			w[field] = next
		} else if next == nil {
			return
		}
		w = next
	}
}

// A read overlaps a write if either path contains the other. The
// writer can use another view of the same memory at any depth.
func (w fieldWrites) overlaps(path []*types.Var, views fieldGroups) bool {
	if len(path) == 0 || w == nil {
		return true
	}
	for _, field := range views.group(path[0]) {
		if next, ok := w[field]; ok && next.overlaps(path[1:], views) {
			return true
		}
	}
	return false
}

// A pointer conversion shares the fields themselves. A value conversion
// copies those fields but can still share storage reached through them.
type fieldViews struct {
	fields, shared fieldGroups
}

type guardedWrites struct {
	fields, shared fieldWrites
	// atomic holds the writes by functions of sync/atomic. They matter to
	// a plain read, but not to an atomic one.
	atomic *guardedWrites
	// behind holds the writes to what a slice, map, pointer or interface
	// leads to, which leave that reference itself unchanged.
	behind *guardedWrites
}

func newWrites() *guardedWrites {
	return &guardedWrites{fields: fieldWrites{}, shared: fieldWrites{}}
}

// access says how an expression reads a variable.
type access struct {
	atomic bool // a function of sync/atomic gets the address
	header bool // it compares a reference or takes the length of a slice
	// A function of sync/atomic gets the pointer that the variable holds.
	pointee bool
}

// overlaps reports whether a write may change what the read of path sees.
func (w *guardedWrites) overlaps(path []*types.Var, views fieldViews, read access) bool {
	return w.fields.overlaps(path, views.fields) || w.shared.overlaps(path, views.shared) ||
		!read.atomic && w.atomic != nil && w.atomic.overlaps(path, views, access{header: read.header || read.pointee}) ||
		!read.header && w.behind != nil && w.behind.overlaps(path, views, access{})
}

// atomicOperand returns the variable whose address call passes to a
// function of sync/atomic as the memory to operate on, or nil. It does not
// look through an alias, which could serve for a plain access as well.
func atomicOperand(info *types.Info, call *ast.CallExpr) *ast.UnaryExpr {
	if addr, ok := atomicMemory(info, call).(*ast.UnaryExpr); ok && addr.Op == token.AND {
		return addr
	}
	return nil
}

// atomicMemory returns the pointer to the memory that call operates on, if
// it calls a function of sync/atomic, without the conversions around it.
func atomicMemory(info *types.Info, call *ast.CallExpr) ast.Expr {
	if fn := typeutil.StaticCallee(info, call); !atomicFunction(fn) || len(call.Args) == 0 {
		return nil
	}
	x := ast.Unparen(call.Args[0])
	for {
		conv, ok := x.(*ast.CallExpr)
		if !ok || !info.Types[conv.Fun].IsType() {
			return x
		}
		x = ast.Unparen(conv.Args[0])
	}
}

func atomicFunction(fn *types.Func) bool {
	return fn != nil && fn.Pkg() != nil && fn.Pkg().Path() == "sync/atomic" && fn.Signature().Recv() == nil
}

// Group corresponding fields by index only for types connected by an
// actual conversion.
type fieldGroups map[*types.Var][]*types.Var

func (v fieldGroups) group(field *types.Var) []*types.Var {
	if fields := v[field]; fields != nil {
		return fields
	}
	return []*types.Var{field}
}

// A copy may introduce distinct declarations for corresponding fields,
// including those in element and key types. References still alias.
func (v fieldViews) copied(to, from types.Type) {
	if to == nil || from == nil || to == from {
		return
	}
	switch to.Underlying().(type) {
	case *types.Struct, elementType:
		v.shared.link(to, from)
	}
}

// A conversion in an ensures belongs only to that expression.
func (v fieldViews) with(info *types.Info) fieldViews {
	var local bool
	for x, tv := range info.Types {
		call, ok := x.(*ast.CallExpr)
		if !ok || !info.Types[call.Fun].IsType() || len(call.Args) != 1 {
			continue
		}
		from, to := info.TypeOf(call.Args[0]), tv.Type
		_, value := to.Underlying().(*types.Struct)
		if !value {
			a, aok := from.Underlying().(*types.Pointer)
			b, bok := to.Underlying().(*types.Pointer)
			if !aok || !bok {
				continue
			}
			from, to = a.Elem(), b.Elem()
		}
		if !local {
			v = fieldViews{maps.Clone(v.fields), maps.Clone(v.shared)}
			local = true
		}
		if !value {
			v.fields.link(from, to)
		}
		v.shared.link(from, to)
	}
	return v
}

// elementType covers arrays, slices, maps and pointers.
type elementType interface{ Elem() types.Type }

func (v fieldGroups) link(a, b types.Type) {
	// Two instances of one named type already share field origins.
	// Their elements can lead back to the same pair of instances.
	if n, ok := types.Unalias(a).(*types.Named); ok {
		if m, ok := types.Unalias(b).(*types.Named); ok && n.Origin() == m.Origin() {
			return
		}
	}
	if a == b || !types.IdenticalIgnoreTags(a.Underlying(), b.Underlying()) {
		return
	}
	switch x := a.Underlying().(type) {
	case elementType:
		if m, ok := x.(*types.Map); ok {
			v.link(m.Key(), b.Underlying().(*types.Map).Key())
		}
		v.link(x.Elem(), b.Underlying().(elementType).Elem())
	case *types.Struct:
		v.linkStruct(x, b.Underlying().(*types.Struct))
	}
}

// A constrained literal has the same field layout as each instance,
// even when substituting a type parameter changes a field type.
func (v fieldGroups) linkStruct(x, y *types.Struct) {
	for i := range x.NumFields() {
		left, right := x.Field(i).Origin(), y.Field(i).Origin()
		if left == right || slices.Contains(v[left], right) {
			continue
		}
		fields := slices.Concat(v.group(left), v.group(right))
		for _, field := range fields {
			v[field] = fields
		}
		v.link(x.Field(i).Type(), y.Field(i).Type())
	}
}

// guardedFields finds the fields that a lock guards: fields that some
// assignment in the package may write and whose struct also holds a
// sync.Mutex or sync.RWMutex, see guardedPaths. A field set only by
// composite literals does not change after construction and needs no
// guard.
func (c *Rewriter) guardedFields() *guardedWrites {
	plain := newWrites()
	plain.atomic, plain.behind = newWrites(), newWrites()
	plain.atomic.behind = newWrites()
	into := plain
	// using records the writes of mark apart from the plain ones.
	using := func(w *guardedWrites, mark func()) {
		into = w
		mark()
		into = plain
	}
	// The init functions run before others can read a package variable.
	starting := false
	add := func(w fieldWrites, path []*types.Var) {
		if !starting || path[0].IsField() {
			w.add(path)
		}
	}
	// Keep the remainder of an element path when following its
	// container back to the field that supplied the storage.
	aliasesFrom := func(container binding, keys selections, path []*types.Var) {
		c.traceValues(search{keys: keys, found: func(source ast.Expr, indexes int) {
			skip := 0
			t := c.info.TypeOf(source)
			if sel, ok := ast.Unparen(source).(*ast.SelectorExpr); ok {
				if s := c.info.Selections[sel]; s != nil && s.Kind() != types.FieldVal {
					// The method's receiver aliases the last embedded field.
					skip = 1
					t = s.Obj().(*types.Func).Signature().Recv().Type()
				}
			}
			c.storagePaths(source, skip, indexes, func(base []*types.Var) {
				fields := append(base, path...)
				add(into.fields, fields)
				if t != nil && sharesElement(t, indexes, false) {
					add(into.shared, fields)
				}
			})
		}}, container)
	}
	aliases := func(container ast.Expr, path []*types.Var) { aliasesFrom(single(container), "", path) }
	atomics := map[*ast.UnaryExpr]bool{}
	mark := func(x ast.Expr) {
		c.guardedPaths(c.info, x, 0, aliases, func(path []*types.Var) { add(into.fields, path) })
		if ptr, ok := ast.Unparen(x).(*ast.StarExpr); ok {
			// A store through p can change the pointee, but never
			// writes through the value that it stores there.
			c.storage(ptr.X, func(source ast.Expr) {
				c.storagePaths(source, 0, 0, func(path []*types.Var) {
					add(into.fields, path)
					add(into.shared, path)
				})
			})
		}
	}
	// Replacing a whole struct also writes every field of a lock
	// owner nested in it, even when the target names no field.
	seen := map[types.Type]bool{}
	var whole func(types.Type)
	whole = func(t types.Type) {
		if t == nil || seen[t] {
			return
		}
		seen[t] = true
		switch u := t.Underlying().(type) {
		case *types.Array:
			whole(u.Elem())
		case *types.Struct:
			lock := c.holdsMutex(u)
			for field := range u.Fields() {
				if lock {
					plain.fields[field.Origin()] = nil
				}
				whole(field.Type())
			}
		}
	}
	elements := func(x ast.Expr) {
		if t := c.info.TypeOf(x); t != nil {
			if u, ok := t.Underlying().(elementType); ok {
				whole(u.Elem())
			} else {
				whole(t) // storage followed &x back to x
			}
		}
	}
	assign := func(x ast.Expr) {
		if x == nil {
			return
		}
		if id, ok := ast.Unparen(x).(*ast.Ident); ok && c.info.Uses[id] == nil {
			return // new variable or blank identifier
		}
		mark(x)
		t := c.info.TypeOf(x)
		whole(t)
		// In a generic helper such as write[T any](p *T, v T),
		// the arguments supply the concrete type of *p.
		if _, ok := t.(*types.TypeParam); ok {
			switch ast.Unparen(x).(type) {
			case *ast.StarExpr, *ast.IndexExpr:
				c.storage(x, elements)
			}
		}
	}
	atStart := map[ast.Node]bool{}
	for _, file := range c.files {
		for _, decl := range file.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil && fn.Name.Name == "init" && fn.Body != nil {
				ast.Inspect(fn.Body, func(n ast.Node) bool {
					switch n.(type) {
					case *ast.FuncLit:
						return false // can run later
					case *ast.AssignStmt, *ast.IncDecStmt, *ast.RangeStmt:
						atStart[n] = true
					}
					return true
				})
			}
		}
	}
	for _, file := range c.files {
		ast.Inspect(file, func(n ast.Node) bool {
			starting = atStart[n]
			switch n := n.(type) {
			case *ast.SliceExpr:
				// Slicing an array exposes its elements through a mutable alias.
				if _, ok := c.info.TypeOf(n.X).Underlying().(*types.Array); ok {
					mark(n.X)
				}
			case *ast.CallExpr:
				if addr := atomicOperand(c.info, n); addr != nil {
					atomics[addr] = true
					using(plain.atomic, func() { mark(addr.X) })
				}
				for _, o := range c.opaqueCalls(n) {
					if collection(o.fn) != otherOp && !sorts(o.fn) {
						continue
					}
					if atomicFunction(o.fn) && len(o.args) > 0 && !listed(o.fn, o.lib.reads) {
						// The case above covers &v, whose memory v names.
						using(plain.atomic.behind, func() { aliasesFrom(o.args[0], "", nil) })
					}
					c.opaqueWrites(&o, func(b binding, keys selections) {
						using(plain.behind, func() { aliasesFrom(b, keys, nil) })
					}, whole)
				}
				if c.writesElements(n) {
					elements(n.Args[0])
					aliases(n.Args[0], nil)
					c.storage(n.Args[0], elements)
				}
			case *ast.AssignStmt:
				for _, x := range n.Lhs {
					assign(x)
				}
			case *ast.UnaryExpr:
				// A pointer to a field can write it through an alias, even
				// in another package. Treat taking its address as a write.
				if n.Op == token.AND && !atomics[n] {
					mark(n.X)
				}
			case *ast.SelectorExpr:
				if s := c.info.Selections[n]; s != nil && s.Kind() == types.MethodVal {
					// Taking a pointer method value can take the field's
					// address just as an explicit & does.
					recv := s.Obj().(*types.Func).Signature().Recv().Type()
					if ptr, ok := recv.Underlying().(*types.Pointer); ok {
						switch syncType(ptr.Elem()) {
						case "sync.Mutex", "sync.RWMutex", "sync.WaitGroup", "sync.Once", "sync.Cond":
							// The lock state stubs read these primitives in place.
						default:
							if !atomicField(ptr.Elem()) {
								mark(n)
							}
						}
					}
				}
			case *ast.IncDecStmt:
				mark(n.X)
			case *ast.RangeStmt:
				assign(n.Key)
				assign(n.Value)
			}
			return true
		})
	}
	return plain
}

// Methods on these fields synchronize their own accesses. Assignments
// to the whole field still need the containing object's lock.
func atomicField(t types.Type) bool {
	n, ok := types.Unalias(t).(*types.Named)
	if !ok || n.Obj().Pkg() == nil || n.Obj().Pkg().Path() != "sync/atomic" {
		return false
	}
	switch n.Obj().Name() {
	case "Bool", "Int32", "Int64", "Uint32", "Uint64", "Uintptr", "Pointer", "Value":
		return true
	}
	return false
}

// readPaths returns the guarded paths of the memory that reading sel
// loads: the field itself and each embedded pointer that leads to it.
func (c *Rewriter) readPaths(info *types.Info, sel *ast.SelectorExpr) [][]*types.Var {
	s := info.Selections[sel]
	first := 0
	if s.Kind() != types.FieldVal {
		first = 1 // the last index names the method, not a field
	}
	var paths [][]*types.Var
	for skip := first; skip < len(s.Index()); skip++ {
		c.guardedPaths(info, sel, skip, nil, func(path []*types.Var) {
			if _, ok := path[len(path)-1].Type().Underlying().(*types.Pointer); ok || skip == first {
				paths = append(paths, path)
			}
		})
	}
	return paths
}

// guardedPaths visits the fields from each enclosing lock owner to
// the memory x names, outermost first. In c.stats.n, where only c holds a
// mutex, they are stats and n. It visits none when no enclosing struct
// value holds a mutex, since a pointer on the way leads to memory that
// another lock may guard. A path from a package variable comes last and
// starts with the variable. It leaves out the last skip fields that a
// selector x names or passes through.
func (c *Rewriter) guardedPaths(info *types.Info, x ast.Expr, skip int, aliases func(ast.Expr, []*types.Var), visit func([]*types.Var)) {
	var path []*types.Var
	for {
		switch e := x.(type) {
		case *ast.ParenExpr:
			x = e.X
		case *ast.SliceExpr:
			x = e.X
		case *ast.StarExpr:
			if path != nil {
				return
			}
			x = e.X
		case *ast.IndexExpr:
			if path != nil && !holdsParts(info.TypeOf(e.X)) {
				return
			}
			if aliases != nil {
				aliases(e.X, path)
			}
			x = e.X
		case *ast.SelectorExpr:
			s := info.Selections[e]
			if s == nil || s.Kind() == types.MethodExpr && skip == 0 {
				return
			}
			// A pointer method may take the receiver's address. A
			// read of a promoted receiver already skips the method.
			address := s.Kind() == types.MethodVal && skip == 0
			if address {
				skip = 1
			}
			// The selector can pass through embedded fields.
			var owners []*types.Struct
			var fields []*types.Var
			t := s.Recv()
			pointer := false
			index := s.Index()[:len(s.Index())-skip]
			skip = 0
			for _, i := range index {
				if ptr, ok := t.Underlying().(*types.Pointer); ok {
					t, pointer = ptr.Elem(), true
					owners, fields = nil, nil
				}
				st, ok := t.Underlying().(*types.Struct)
				if !ok {
					return
				}
				owners, fields = append(owners, st), append(fields, st.Field(i).Origin())
				t = st.Field(i).Type()
			}
			if address {
				if _, ok := t.Underlying().(*types.Pointer); ok {
					return // the receiver already holds a pointer
				}
			}
			path = append(fields, path...)
			for i, st := range owners {
				if c.holdsMutex(st) {
					visit(path[i:])
				}
			}
			if pointer {
				return
			}
			x = e.X
		default:
			if v := c.packageVar(info, x); v != nil {
				visit(append([]*types.Var{v}, path...))
			}
			return
		}
	}
}

// holdsMutex reports whether st holds a mutex or a pointer to one, also
// in a struct or array stored inside st. It counts a sync.Locker, a
// sync.Cond, a slice or map of locks and a type of the program with a
// method that locks or unlocks. A field that points to a struct with an
// embedded mutex is not a mutex of st but leads to another object, unless
// st embeds it too. So do the structs in a slice or map.
func (c *Rewriter) holdsMutex(st *types.Struct) bool {
	for f := range st.Fields() {
		if c.mutexType(f.Type(), f.Embedded()) {
			return true
		}
	}
	return false
}

// mutexType follows type arguments through generic callers. For example,
// a function taking V can instantiate box[V] and itself take *sync.Mutex.
// If no concrete argument is visible, the field might still be a lock.
func (c *Rewriter) mutexType(t types.Type, embedded bool) bool {
	type key struct {
		typ                     types.Type
		pointer, embedded, away bool
	}
	var seen map[key]bool
	known := false
	// away is set for the elements of a slice or map.
	var visit func(t types.Type, pointer, embedded, away bool) bool
	visit = func(t types.Type, pointer, embedded, away bool) bool {
		if ptr, ok := t.Underlying().(*types.Pointer); ok {
			if pointer {
				known = true
				return false
			}
			t, pointer = ptr.Elem(), true
		}
		// A cycle can cross an array or type argument before returning
		// to a named container. The same type can contribute a lock
		// in one position but lead to a separate object in another.
		t = types.Unalias(t)
		switch t.(type) {
		case *types.Named, *types.TypeParam:
			k := key{t, pointer, embedded, away}
			if seen[k] {
				return false
			}
			if seen == nil {
				seen = make(map[key]bool)
			}
			seen[k] = true
		}
		for _, name := range []string{"Lock", "Unlock", "RLock", "RUnlock"} {
			method, index, _ := types.LookupFieldOrMethod(t, true, nil, name)
			if method != nil && lockSignature(method) && (len(index) == 1 || !pointer && !away || embedded) {
				return true
			}
		}
		p, ok := t.(*types.TypeParam)
		if !ok {
			known = true
			switch {
			case syncType(t) != "":
				// The others guard only their own state.
				return syncType(t) == "sync.Cond"
			case pointer:
				return false
			}
			switch u := t.Underlying().(type) {
			case *types.Struct:
				for f := range u.Fields() {
					if !away && visit(f.Type(), false, f.Embedded(), false) {
						return true
					}
				}
			case *types.Array:
				return visit(u.Elem(), false, false, away)
			case *types.Slice, *types.Map:
				return visit(u.(elementType).Elem(), false, false, true)
			}
			return false
		}
		args := c.typeArguments(p)
		if len(args) == 0 {
			return true
		}
		for _, arg := range args {
			if visit(arg, pointer, embedded, away) {
				return true
			}
		}
		return false
	}
	return visit(t, false, embedded, false) || !known
}

// typeArguments follows the instances visible to the package. Exported
// declarations can have other callers, so leave their arguments unknown.
func (c *Rewriter) typeArguments(p *types.TypeParam) []types.Type {
	if c.arguments != nil {
		return c.arguments[p]
	}
	c.arguments = make(map[*types.TypeParam][]types.Type)
	receivers := map[*ast.Ident]bool{}
	for _, file := range c.files {
		for _, decl := range file.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok {
				if id, generic := receiverBase(fn); generic {
					receivers[id] = true
				}
			}
		}
	}
	type generic interface{ TypeParams() *types.TypeParamList }
	for id, inst := range c.info.Instances {
		obj := c.info.Uses[id]
		if obj == nil || obj.Exported() || obj.Pkg() != c.pkg {
			continue
		}
		g, ok := obj.Type().(generic)
		if !ok || g.TypeParams().Len() != inst.TypeArgs.Len() {
			continue
		}
		for i := range inst.TypeArgs.Len() {
			param, arg := g.TypeParams().At(i), inst.TypeArgs.At(i)
			if receivers[id] {
				// A receiver declares a fresh parameter for the original
				// one. It gets its arguments from the type, not vice versa.
				if recv, ok := arg.(*types.TypeParam); ok {
					c.arguments[recv] = append(c.arguments[recv], param)
				}
			} else {
				c.arguments[param] = append(c.arguments[param], arg)
			}
		}
	}
	return c.arguments[p]
}

// holdsParts reports whether guardedPaths tracks a field or element
// as part of the enclosing value.
func holdsParts(t types.Type) bool {
	// Indexing permits a mix of slices and arrays even when
	// the constraint has no single underlying literal type.
	return gosource.SomeTerm(t, func(u types.Type) bool {
		switch u.(type) {
		case *types.Struct, *types.Array, *types.Slice:
			return true
		}
		return false
	})
}
