package compiler

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"slices"
	"strings"
)

// snapshot names the copyable form of the shared world.
func (p *program) snapshot() string {
	if p.controlled {
		return lowerFirst(p.world) + "Snapshot"
	}
	return p.world
}

// writeSnapshot emits the shared fields with locks and waiters represented as
// values.
func (p *program) writeSnapshot(b *bytes.Buffer) {
	fmt.Fprintf(b, "\n// %[1]s holds shared data and synchronization state by value.\ntype %[1]s struct{\n", p.snapshot())
	for _, v := range p.fields {
		typ := v.typ
		if t := primitiveType[typ]; t != "" {
			typ = t
		}
		switch typ {
		case "sync.Mutex":
			typ = "schedtest.LockState"
		case "sync.Cond":
			typ = "schedtest.Waiters"
		}
		fmt.Fprintf(b, "%s %s\n", v.name, typ)
	}
	b.WriteString("}\n")
}

// locker names the lock a condition waits on. An RWMutex locker takes the
// write lock, or the read lock when bound through RLocker.
type locker struct {
	field    string
	rw, read bool
}

// bindConds finds each condition's locker from assignments such as
// c.L = &w.mu, c.L = w.rw.RLocker() or c = sync.Cond{L: &w.mu} anywhere in
// the package. A condition without one uses the world's only sync.Mutex,
// so it fails for code that may set L in a way it cannot follow.
func (p *program) bindConds(fn ast.Node, st *types.Struct, mutexes int) map[string]locker {
	fields := map[*types.Var]bool{}
	for f := range st.Fields() {
		fields[f] = true
	}
	field := func(e ast.Expr, typ string) string {
		sel, ok := ast.Unparen(e).(*ast.SelectorExpr)
		if !ok {
			return ""
		}
		v, _ := p.info.Uses[sel.Sel].(*types.Var)
		if !fields[v] || types.Unalias(v.Type()).String() != typ {
			return ""
		}
		return v.Name()
	}
	bound := map[string]locker{}
	// bind records the locker that cond gets in the given world, which is
	// nil if no variable holds it yet.
	bind := func(n ast.Node, world ast.Expr, cond string, rhs ast.Expr) {
		var l locker
		var lock ast.Expr
		switch rhs := ast.Unparen(rhs).(type) {
		case *ast.UnaryExpr:
			if rhs.Op != token.AND {
				break
			}
			lock = rhs.X
			if l.field = field(lock, "sync.Mutex"); l.field == "" {
				l.field, l.rw = field(lock, "sync.RWMutex"), true
			}
		case *ast.CallExpr:
			if s, ok := rhs.Fun.(*ast.SelectorExpr); ok && s.Sel.Name == "RLocker" && len(rhs.Args) == 0 {
				lock = s.X
				l = locker{field(lock, "sync.RWMutex"), true, true}
			}
		}
		if l.field == "" || !p.sameVar(world, base(lock)) {
			p.fail(n, cond+".L must be a mutex field of the same world")
		}
		if old, ok := bound[cond]; ok && old != l {
			p.fail(n, cond+".L is bound to two lockers")
		}
		p.use(n.Pos())
		bound[cond] = l
	}
	// set binds a condition field that receives a whole value.
	set := func(n ast.Node, world ast.Expr, cond string, value ast.Expr) {
		lit, ok := ast.Unparen(value).(*ast.CompositeLit)
		if !ok {
			p.fail(n, "assign "+cond+".L directly; cannot tell which mutex this value uses")
		}
		for _, elt := range lit.Elts {
			if kv, ok := elt.(*ast.KeyValueExpr); ok {
				if key, ok := kv.Key.(*ast.Ident); ok && key.Name == "L" {
					bind(kv, world, cond, kv.Value)
				}
			}
		}
	}
	isCond := func(t types.Type) bool { return t != nil && types.Unalias(t).String() == "sync.Cond" }
	var indirect ast.Node             // sets L through a pointer
	worlds := map[ast.Expr]ast.Expr{} // variables by the literal assigned to them
	p.assignments(func(as ast.Node, lhs, rhs ast.Expr) {
		if cond := field(lhs, "sync.Cond"); cond != "" {
			set(as, base(lhs), cond, rhs)
			return
		}
		if t := p.info.TypeOf(lhs); rhs != nil && t != nil && t.Underlying() == st {
			worlds[ast.Unparen(rhs)] = lhs
		}
		if star, ok := ast.Unparen(lhs).(*ast.StarExpr); ok && isCond(p.info.TypeOf(star)) {
			indirect = as
		}
		sel, ok := ast.Unparen(lhs).(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "L" {
			return
		}
		if cond := field(sel.X, "sync.Cond"); cond != "" {
			bind(as, base(sel.X), cond, rhs)
			return
		}
		_, star := ast.Unparen(sel.X).(*ast.StarExpr)
		ptr, ok := types.Unalias(p.info.TypeOf(sel.X)).(*types.Pointer)
		if star && isCond(p.info.TypeOf(sel.X)) || ok && isCond(ptr.Elem()) {
			indirect = as
		}
	})
	addressed := map[string]ast.Node{}
	p.inspect(func(n ast.Node) {
		switch n := n.(type) {
		case *ast.UnaryExpr:
			if n.Op != token.AND {
				break
			}
			if cond := field(n.X, "sync.Cond"); cond != "" {
				addressed[cond] = n
			}
			if sel, ok := ast.Unparen(n.X).(*ast.SelectorExpr); ok && sel.Sel.Name == "L" {
				if cond := field(sel.X, "sync.Cond"); cond != "" {
					p.fail(n, "assign "+cond+".L directly; a pointer to it may set another mutex")
				}
			}
		case *ast.CompositeLit:
			p.literalFields(n, st, func(v *types.Var, value ast.Expr) {
				if isCond(v.Type()) {
					set(value, worlds[n], v.Name(), value)
				}
			})
		}
	})
	copied := p.copies(st)
	for f := range st.Fields() {
		if !isCond(f.Type()) {
			continue
		}
		if n := addressed[f.Name()]; n != nil && (indirect != nil || bound[f.Name()].field == "") {
			p.fail(n, "assign "+f.Name()+".L directly; a pointer to the condition may set another mutex")
		}
		if n := copied; n != nil && bound[f.Name()].field != "" {
			p.fail(n, "copy of a world whose "+f.Name()+".L names the mutex of the original")
		}
		if bound[f.Name()].field != "" {
			continue
		}
		if mutexes != 1 {
			p.fail(fn, "assign "+f.Name()+".L to name its mutex, or use exactly one sync.Mutex")
		}
		bound[f.Name()] = locker{field: p.lock()[len("w."):]}
	}
	return bound
}

// base returns the world expression in a selection of one of its fields or
// methods.
func base(sel ast.Expr) ast.Expr { return ast.Unparen(sel).(*ast.SelectorExpr).X }

// sameVar reports whether two expressions name the same variable through
// the same chain of field selections and indices. It ignores parentheses,
// & and *, so a pointer and the value it points to count as the same.
func (p *source) sameVar(x, y ast.Expr) bool {
	strip := func(x ast.Expr) ast.Expr {
		for {
			switch e := x.(type) {
			case *ast.ParenExpr:
				x = e.X
			case *ast.StarExpr:
				x = e.X
			case *ast.UnaryExpr:
				if e.Op != token.AND {
					return x
				}
				x = e.X
			default:
				return x
			}
		}
	}
	switch x := strip(x).(type) {
	case *ast.Ident:
		y, ok := strip(y).(*ast.Ident)
		return ok && p.info.ObjectOf(x) != nil && p.info.ObjectOf(x) == p.info.ObjectOf(y)
	case *ast.SelectorExpr:
		y, ok := strip(y).(*ast.SelectorExpr)
		return ok && p.info.ObjectOf(x.Sel) == p.info.ObjectOf(y.Sel) && p.sameVar(x.X, y.X)
	case *ast.IndexExpr:
		y, ok := strip(y).(*ast.IndexExpr)
		if !ok || !p.sameVar(x.X, y.X) {
			return false
		}
		i, j := p.info.Types[x.Index].Value, p.info.Types[y.Index].Value
		return i != nil && j != nil && i.ExactString() == j.ExactString() || p.sameVar(x.Index, y.Index)
	}
	return false
}

// holds reports whether a value of type t contains one of st.
func holds(t types.Type, st *types.Struct) bool {
	switch u := t.Underlying().(type) {
	case *types.Struct:
		if u == st {
			return true
		}
		for f := range u.Fields() {
			if holds(f.Type(), st) {
				return true
			}
		}
	case *types.Array:
		return holds(u.Elem(), st)
	}
	return false
}

// copies returns a place in the package that copies a value holding st from
// a variable, or nil. The copy keeps the functions and lockers of the
// original, while a plan has only one world.
func (p *source) copies(st *types.Struct) (found ast.Node) {
	for _, file := range p.files {
		if p.generated[file] {
			continue
		}
		ast.PreorderStack(file, nil, func(n ast.Node, stack []ast.Node) bool {
			x, ok := n.(ast.Expr)
			if !ok || found != nil {
				return found == nil
			}
			if sel, ok := x.(*ast.SelectorExpr); ok && p.copiesReceiver(sel, st) {
				found = n
				return false
			}
			if t := p.info.TypeOf(x); t == nil || !holds(t, st) {
				return true
			}
			parent := stack[len(stack)-1]
			if r, ok := parent.(*ast.RangeStmt); ok && r.Value == n {
				found = n
				return false
			}
			switch n.(type) {
			case *ast.Ident, *ast.SelectorExpr, *ast.IndexExpr, *ast.StarExpr:
			default:
				return true
			}
			if !p.info.Types[x].IsValue() {
				return true
			}
			switch parent := parent.(type) {
			case *ast.ParenExpr, *ast.SelectorExpr, *ast.IndexExpr, *ast.SliceExpr, *ast.UnaryExpr:
			case *ast.AssignStmt:
				if slices.Contains(parent.Rhs, x) {
					found = n
				}
			case *ast.RangeStmt:
				if parent.Value != nil {
					found = n // the loop copies the array and the element
				}
			case *ast.CallExpr:
				if !p.builtin(parent, "len") && !p.builtin(parent, "cap") {
					found = n
				}
			default:
				found = n
			}
			return found == nil
		})
	}
	return found
}

// copiesReceiver reports whether sel selects a method with a value receiver
// that holds st, and gets it from a variable. A temporary has no original
// that the copy could differ from.
func (p *source) copiesReceiver(sel *ast.SelectorExpr, st *types.Struct) bool {
	s := p.info.Selections[sel]
	if s == nil || s.Kind() == types.FieldVal {
		return false
	}
	if iface, ok := s.Recv().Underlying().(*types.Interface); ok {
		// The interface can hold a pointer to any type of the package.
		for _, name := range p.pkg.Scope().Names() {
			obj, ok := p.pkg.Scope().Lookup(name).(*types.TypeName)
			if !ok {
				continue
			}
			t, ok := obj.Type().(*types.Named)
			if !ok || t.TypeParams() != nil || types.IsInterface(t) || !types.Implements(types.NewPointer(t), iface) {
				continue
			}
			m, _, _ := types.LookupFieldOrMethod(t, true, p.pkg, sel.Sel.Name)
			if fn, ok := m.(*types.Func); ok && holds(fn.Signature().Recv().Type(), st) {
				return true
			}
		}
		return false
	}
	if !holds(s.Obj().(*types.Func).Signature().Recv().Type(), st) {
		return false
	}
	if s.Indirect() {
		return true
	}
	if s.Kind() == types.MethodExpr {
		return false // the call passes the receiver as an argument
	}
	switch ast.Unparen(sel.X).(type) {
	case *ast.Ident, *ast.SelectorExpr, *ast.IndexExpr, *ast.StarExpr:
		return true
	}
	return false
}

// inspect calls visit for each node of the package's source files, skipping
// files that schedgen wrote.
func (p *source) inspect(visit func(ast.Node)) {
	for _, file := range p.files {
		if p.generated[file] {
			continue
		}
		ast.Inspect(file, func(n ast.Node) bool {
			if n != nil {
				visit(n)
			}
			return true
		})
	}
}

// assignments calls visit for each assignment in the package's source
// files. rhs is nil when lhs receives one of several results or a value
// from a range loop.
func (p *source) assignments(visit func(as ast.Node, lhs, rhs ast.Expr)) {
	p.inspect(func(n ast.Node) {
		switch n := n.(type) {
		case *ast.AssignStmt:
			for k, lhs := range n.Lhs {
				var rhs ast.Expr
				if len(n.Lhs) == len(n.Rhs) {
					rhs = n.Rhs[k]
				}
				visit(n, lhs, rhs)
			}
		case *ast.RangeStmt:
			for _, lhs := range []ast.Expr{n.Key, n.Value} {
				if lhs != nil {
					visit(n, lhs, nil)
				}
			}
		}
	})
}

// literalFields calls visit for each field that a composite literal of st
// sets.
func (p *source) literalFields(lit *ast.CompositeLit, st *types.Struct, visit func(field *types.Var, value ast.Expr)) {
	t := p.info.TypeOf(lit)
	if t == nil {
		return
	}
	// The literals in []*World{{}} have the pointer type.
	if ptr, ok := t.Underlying().(*types.Pointer); ok {
		t = ptr.Elem()
	}
	if t.Underlying() != st {
		return
	}
	for i, elt := range lit.Elts {
		if kv, ok := elt.(*ast.KeyValueExpr); ok {
			if v, ok := p.info.Uses[kv.Key.(*ast.Ident)].(*types.Var); ok {
				visit(v, kv.Value)
			}
			continue
		}
		visit(st.Field(i), elt)
	}
}

// callsTryLock reports whether the package's source calls TryLock or TryRLock
// on a sync.RWMutex.
func (p *source) callsTryLock() bool {
	return slices.ContainsFunc(p.files, func(file *ast.File) bool {
		found := false
		if !p.generated[file] {
			ast.Inspect(file, func(n ast.Node) bool {
				if id, ok := n.(*ast.Ident); ok && strings.HasPrefix(id.Name, "Try") {
					fn, ok := p.info.Uses[id].(*types.Func)
					found = found || ok && strings.HasPrefix(fn.FullName(), "(*sync.RWMutex).Try")
				}
				return !found
			})
		}
		return found
	})
}

// held returns a LockState that is locked while the condition's locker is
// held, for Count, Signal and Broadcast. A condition over RLocker accepts
// either side of the RWMutex, since writers usually notify readers.
func (p *program) held(cond string) string {
	l := p.lockers[cond]
	switch {
	case l.read:
		return "schedtest.LockState(w." + l.field + ".Writing||w." + l.field + ".Readers>0)"
	case l.rw:
		return "schedtest.LockState(w." + l.field + ".Writing)"
	}
	return "w." + l.field
}

// lock returns the expression for the world's mutex, or an empty string if
// absent.
func (p *program) lock() string {
	for _, v := range p.fields {
		if v.typ == "sync.Mutex" {
			return "w." + v.name
		}
	}
	return ""
}

// syncOffer emits choices for synchronization gates. Wait has already released
// the lock and only needs to reacquire it. Signal yields when it can choose
// among waiters.
func (p *program) syncOffer(i instruction) string {
	if i.ready != "" {
		return "return " + i.label + "," + i.ready
	}
	switch i.method {
	case "Lock":
		return fmt.Sprintf("return %q,%s.Ready()", "lock "+i.receiver, "w."+i.receiver)
	case "Wait":
		// A write locker only needs the notification here. Its lock
		// gate follows.
		l, m := p.lockers[i.receiver], p.held(i.receiver)
		switch {
		case l.read:
			m = "schedtest.LockState(w." + l.field + ".CanRead()==0)"
		case l.rw:
			m = "false"
		}
		return fmt.Sprintf("return %q,w.%s.Ready(%s,id)", "reacquire "+i.receiver, i.receiver, m)
	case "Signal":
		return fmt.Sprintf("return %q,w.%s.Count(%s)", "signal "+i.receiver, i.receiver, p.held(i.receiver))
	}
	return fmt.Sprintf("return %s,%d", i.label, i.variants)
}

// writeResumeHeader starts a resume method with an actor ID when the operation
// needs one.
func (p *program) writeResumeHeader(b *bytes.Buffer, name string, withID bool) {
	id, args := "", "w"
	if withID {
		id, args = "id,", "w,id"
	}
	fmt.Fprintf(b, "\n// Resume applies the selected variant and stops at the next gate or return.\nfunc(f *%s) Resume(w *%s,%svariant int){\n", name, p.snapshot(), id)
	fmt.Fprintf(b, "if _,n:=f.Offer(%s);variant<0||variant>=n{panic(\"invalid variant\")}\n", args)
}

// writeSyncResume emits the state changes that complete a synchronization
// gate.
func (p *program) writeSyncResume(b *bytes.Buffer, name string) {
	fmt.Fprintf(b, "\n// Offer reports the pending operation and its enabled choice count.\nfunc(f *%s) Offer(w *%s,id int)(string,int){switch f.PC{\n", name, p.snapshot())
	for pc, i := range p.code {
		if i.gate() {
			fmt.Fprintf(b, "case %d:%s\n", p.pc(pc), p.syncOffer(i))
		}
	}
	b.WriteString("case -1:return \"\",0\ndefault:panic(\"invalid frame position\")}}\n")
	p.writeResumeHeader(b, name, true)
	p.writeTemps(b)
	b.WriteString("switch f.PC{\n")
	for pc, i := range p.code {
		if !i.gate() {
			continue
		}
		fmt.Fprintf(b, "case %d:\n", p.pc(pc))
		switch i.method {
		case "Lock":
			i.stmt = "w." + i.receiver + ".Lock()"
		case "Wait":
			l := p.lockers[i.receiver]
			switch {
			case l.read:
				i.stmt = "w." + l.field + ".RLock()"
			case l.rw:
				i.stmt = "w." + l.field + ".Request()"
			default:
				i.stmt = "w." + l.field + ".Lock()"
			}
		case "Signal":
			i.stmt = fmt.Sprintf("w.%s.Signal(%s,variant)", i.receiver, p.held(i.receiver))
		}
		i.next = p.pc(i.next)
		i.writeAction(b)
	}
	b.WriteString("}\nfor f.PC>=0{switch f.PC{\n")
	unlock := ""
	for pc, i := range p.code {
		fmt.Fprintf(b, "case %d:\n", p.pc(pc))
		if i.gate() {
			p.clearDead(b, i)
			switch i.method {
			case "Wait":
				switch l := p.lockers[i.receiver]; {
				case l.read:
					fmt.Fprintf(b, "w.%s.RUnlock()\nw.%s.Add(id)\n", l.field, i.receiver)
				case l.rw:
					fmt.Fprintf(b, "w.%s.Unlock()\nw.%s.Add(id)\n", l.field, i.receiver)
				default:
					fmt.Fprintf(b, "w.%s.Wait(&w.%s,id)\n", i.receiver, l.field)
				}
			case "Signal":
				m := p.held(i.receiver)
				fmt.Fprintf(b, "if w.%s.Count(%s)>1{return}\nw.%s.Signal(%s,0)\nf.PC=%d\n", i.receiver, m, i.receiver, m, p.pc(i.next))
				continue
			}
			b.WriteString("return\n")
			continue
		}
		if i.deferred {
			unlock = i.stmt[len("defer "):]
			i.stmt = ""
		}
		if i.method == "Broadcast" {
			i.stmt = fmt.Sprintf("w.%s.Broadcast(%s)", i.receiver, p.held(i.receiver))
		}
		i.next, i.other = p.pc(i.next), p.pc(i.other)
		i.writeAction(b)
	}
	b.WriteString("default:panic(\"invalid frame position\")}}\n")
	if unlock != "" {
		fmt.Fprintln(b, unlock)
	}
	fmt.Fprintf(b, "*f=%s{PC:-1}}\n", name)
}
