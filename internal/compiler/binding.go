package compiler

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"go/version"
	"maps"
	"slices"
	"strings"
)

// A plan has one world. It inlines the function that a OnceFunc field runs
// and names the lock that a condition uses, so both must be known from the
// source. This file accepts the uses of those fields that leave no doubt
// and refuses the rest: a field is set only by name, on the world that its
// value refers to, and no copy of that world exists.

// bindings holds the results of package-wide checks shared by every
// actor with this world.
type bindings struct {
	onces   map[string]onceFunc
	lockers map[string]locker
	copied  ast.Node
	checked bool
}

// locker names the lock a condition waits on. An RWMutex locker takes the
// write lock, or the read lock when bound through RLocker.
type locker struct {
	field    string
	rw, read bool
}

// onceFunc is the function a world field receives from sync.OnceFunc,
// OnceValue or OnceValues: a literal that names the world through root,
// or a method value.
type onceFunc struct {
	fn      ast.Expr
	root    types.Object
	results int
}

// use is what the code around an expression does with it.
type use int

const (
	read    use = iota // evaluates it, or selects something in it
	set                // stores into it
	pointed            // takes its address
	cleared            // resets a field on an existing world
)

// outerParens includes any surrounding parentheses in x.
func outerParens(x ast.Expr, stack []ast.Node) (ast.Expr, []ast.Node) {
	for {
		paren, ok := stack[len(stack)-1].(*ast.ParenExpr)
		if !ok {
			return x, stack
		}
		x, stack = paren, stack[:len(stack)-1]
	}
}

// useOf classifies a use of x, which has the given ancestors. For a store,
// value is the expression stored, or nil when it is one of several results
// or comes from a range loop. outer holds the ancestors above any
// parentheses.
func useOf(x ast.Expr, stack []ast.Node) (how use, value ast.Expr, outer []ast.Node) {
	x, stack = outerParens(x, stack)
	switch parent := stack[len(stack)-1].(type) {
	case *ast.AssignStmt:
		if i := slices.Index(parent.Lhs, x); i >= 0 {
			if len(parent.Lhs) == len(parent.Rhs) {
				value = parent.Rhs[i]
			}
			return set, value, stack
		}
	case *ast.RangeStmt:
		if parent.Key == x || parent.Value == x {
			return set, nil, stack
		}
	case *ast.UnaryExpr:
		if parent.Op == token.AND {
			return pointed, nil, stack
		}
	}
	return read, nil, stack
}

// fieldUse is one mention of a field of the world.
type fieldUse struct {
	at    ast.Node
	world ast.Expr // holds the field, or nil for a literal without a variable
	how   use
	value ast.Expr
	outer []ast.Node
}

// fieldUses calls visit for each mention of a field of st, including the
// ones in composite literals.
func (p *source) fieldUses(st *types.Struct, visit func(field *types.Var, u fieldUse)) {
	fields := map[*types.Var]bool{}
	for f := range st.Fields() {
		fields[f] = true
	}
	p.inspect(func(n ast.Node, stack []ast.Node) {
		switch n := n.(type) {
		case *ast.SelectorExpr:
			if v, _ := p.info.Uses[n.Sel].(*types.Var); fields[v] {
				u := fieldUse{at: n, world: n.X}
				u.how, u.value, u.outer = useOf(n, stack)
				if u.how == set && emptyCond(v, u.value) {
					if p.bindsNext(n.X, v, u.outer) {
						return
					}
					u.how = cleared
				}
				visit(v, u)
			}
		case *ast.CallExpr:
			if p.builtin(n, "clear") && len(n.Args) == 1 && sliceHolds(p.info.TypeOf(n.Args[0]), st) {
				for f := range st.Fields() {
					visit(f, fieldUse{at: n, how: cleared})
				}
			}
		case *ast.AssignStmt:
			// A fresh value can still overwrite an existing world, even
			// through a struct or array that contains it. Direct world
			// literals below can supply bindings for individual fields.
			for i, lhs := range n.Lhs {
				if id, ok := ast.Unparen(lhs).(*ast.Ident); ok && (id.Name == "_" || p.info.Defs[id] != nil) {
					continue
				}
				t := p.info.TypeOf(lhs)
				if t == nil || !holds(t, st) {
					continue
				}
				rhs := n.Rhs[0]
				if len(n.Rhs) == len(n.Lhs) {
					rhs = n.Rhs[i]
				}
				switch ast.Unparen(rhs).(type) {
				case *ast.CompositeLit:
					if t.Underlying() == st {
						continue
					}
				case *ast.CallExpr:
				default:
					continue // copies checks values taken from variables
				}
				for f := range st.Fields() {
					if t.Underlying() != st || !p.bindsNext(lhs, f, append(stack, n)) {
						visit(f, fieldUse{at: rhs, how: cleared})
					}
				}
			}
		case *ast.CompositeLit:
			// The literals in []*World{{}} have the pointer type.
			if t := p.info.TypeOf(n); t == nil || pointee(t).Underlying() != st {
				return
			}
			var world ast.Expr
			var reset map[*types.Var]bool
			x, stack := outerParens(n, stack)
			if as, ok := stack[len(stack)-1].(*ast.AssignStmt); ok && len(as.Lhs) == len(as.Rhs) {
				world = as.Lhs[slices.Index(as.Rhs, x)]
				id, _ := world.(*ast.Ident)
				if id == nil || id.Name != "_" && p.info.Defs[id] == nil {
					reset = maps.Clone(fields)
				}
			}
			for i, elt := range n.Elts {
				v, value := st.Field(i), elt
				if kv, ok := elt.(*ast.KeyValueExpr); ok {
					v, _ = p.info.Uses[kv.Key.(*ast.Ident)].(*types.Var)
					value = kv.Value
				}
				if v != nil {
					if !p.info.Types[value].IsNil() && !emptyCond(v, value) {
						delete(reset, v)
					}
					visit(v, fieldUse{at: value, world: world, how: set, value: value})
				}
			}
			// A literal assigned over an existing world also writes every
			// omitted field. It can erase a previously inferred binding.
			if len(reset) == 0 {
				return
			}
			for f := range st.Fields() {
				if reset[f] && !p.bindsNext(world, f, stack) {
					visit(f, fieldUse{at: n, world: world, how: cleared})
				}
			}
		}
	})
}

func emptyCond(v *types.Var, x ast.Expr) bool {
	lit, ok := ast.Unparen(x).(*ast.CompositeLit)
	return ok && len(lit.Elts) == 0 && syncType(v.Type()) == "sync.Cond"
}

// bindsNext recognizes initialization in two statements. The ordinary
// field checks still validate the binding in the second statement.
func (p *source) bindsNext(world ast.Expr, field *types.Var, stack []ast.Node) bool {
	block, ok := stack[len(stack)-2].(*ast.BlockStmt)
	if !ok {
		return false
	}
	// A parallel assignment can also change the world pointer or index.
	reset, ok := stack[len(stack)-1].(*ast.AssignStmt)
	if !ok || len(reset.Lhs) != 1 {
		return false
	}
	i := slices.Index(block.List, ast.Stmt(reset)) + 1
	if i == 0 || i >= len(block.List) {
		return false
	}
	as, ok := block.List[i].(*ast.AssignStmt)
	if !ok || len(as.Lhs) != 1 {
		return false
	}
	sel, ok := ast.Unparen(as.Lhs[0]).(*ast.SelectorExpr)
	if ok && syncType(field.Type()) == "sync.Cond" && sel.Sel.Name == "L" {
		sel, ok = ast.Unparen(sel.X).(*ast.SelectorExpr)
	}
	return ok && p.info.Uses[sel.Sel] == field && p.sameVar(world, sel.X)
}

// bindConds finds each condition's locker from assignments such as
// c.L = &w.mu, c.L = w.rw.RLocker() or c = sync.Cond{L: &w.mu} anywhere in
// the package. A condition without one uses the world's only sync.Mutex.
func (p *program) bindConds(fn ast.Node, st *types.Struct, onlyMutex string) map[string]locker {
	if known := p.bindings[st].lockers; known != nil {
		return known
	}
	bound := map[string]locker{}
	// bind records the locker that cond gets in the given world.
	bind := func(n ast.Node, world ast.Expr, cond string, rhs ast.Expr) {
		l, lock := p.locker(st, rhs)
		if l.field == "" || !p.sameVar(world, lock) {
			p.fail(n, cond+".L must be a mutex field of the same world")
		}
		if old, ok := bound[cond]; ok && old != l {
			p.fail(n, cond+".L is bound to two lockers")
		}
		p.use(n.Pos())
		bound[cond] = l
	}
	p.fieldUses(st, func(v *types.Var, u fieldUse) {
		if syncType(v.Type()) != "sync.Cond" {
			return
		}
		cond := v.Name()
		switch u.how {
		case cleared:
			p.fail(u.at, "assignment clears "+cond+".L; assign its locker immediately after initialization")
		case set:
			lit, ok := ast.Unparen(u.value).(*ast.CompositeLit)
			if !ok {
				p.fail(u.at, "assign "+cond+".L directly; cannot tell which mutex this value uses")
			}
			for _, elt := range lit.Elts {
				if kv, ok := elt.(*ast.KeyValueExpr); ok && kv.Key.(*ast.Ident).Name == "L" {
					bind(kv, u.world, cond, kv.Value)
				}
			}
			return
		case pointed:
			p.fail(u.at, "assign "+cond+".L directly; a pointer to the condition may set another mutex")
		}
		sel, ok := u.outer[len(u.outer)-1].(*ast.SelectorExpr)
		if !ok {
			p.fail(u.at, "copy of the condition "+cond)
		}
		if sel.Sel.Name != "L" {
			return // a method, which cannot change L
		}
		switch how, value, _ := useOf(sel, u.outer[:len(u.outer)-1]); how {
		case set:
			bind(sel, u.world, cond, value)
		case pointed:
			p.fail(sel, "assign "+cond+".L directly; a pointer to it may set another mutex")
		}
	})
	var copied ast.Node
	if len(bound) > 0 {
		copied = p.copies(st)
	} else if onlyMutex != "" {
		// Copies of an unbound world are safe, but a different struct
		// can bind the condition through fields that fieldUses cannot see.
		p.inspect(func(n ast.Node, _ []ast.Node) {
			if p.changesFields(n, st) {
				p.fail(n, "cannot tell which mutex the converted world uses")
			}
		})
	}
	for f := range st.Fields() {
		if syncType(f.Type()) != "sync.Cond" {
			continue
		}
		if bound[f.Name()].field != "" {
			if copied != nil {
				p.fail(copied, "copy of a world whose "+f.Name()+".L names the mutex of the original")
			}
			continue
		}
		if onlyMutex == "" {
			p.fail(fn, "assign "+f.Name()+".L to name its mutex, or use exactly one sync.Mutex")
		}
		bound[f.Name()] = locker{field: onlyMutex}
	}
	p.bindings[st].lockers = bound
	return bound
}

// locker reads &w.mu, &w.rw or w.rw.RLocker(), where mu and rw are fields
// of st, and returns w too. The field is empty for anything else.
func (p *source) locker(st *types.Struct, x ast.Expr) (l locker, world ast.Expr) {
	switch e := ast.Unparen(x).(type) {
	case *ast.UnaryExpr:
		if e.Op != token.AND {
			return l, nil
		}
		x = e.X
	case *ast.CallExpr:
		sel, ok := e.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "RLocker" {
			return l, nil
		}
		x, l.read = sel.X, true
	}
	sel, ok := ast.Unparen(x).(*ast.SelectorExpr)
	if !ok {
		return l, nil
	}
	v, _ := p.info.Uses[sel.Sel].(*types.Var)
	for f := range st.Fields() {
		if f == v {
			typ := syncType(v.Type())
			l.rw = typ == "sync.RWMutex"
			if l.rw || typ == "sync.Mutex" && !l.read {
				l.field = v.Name()
			}
		}
	}
	return l, sel.X
}

// bindOnces finds world fields assigned x.f = sync.OnceFunc(g), or
// OnceValue or OnceValues, anywhere in the package.
func (p *source) bindOnces(st *types.Struct) map[string]onceFunc {
	if known := p.bindings[st]; known != nil {
		return known.onces
	}
	if p.bindings == nil {
		p.bindings = make(map[*types.Struct]*bindings)
	}
	b := new(bindings)
	p.bindings[st] = b
	for f := range st.Fields() {
		switch f.Type().Underlying().(type) {
		case *types.Signature, *types.Interface:
			b.onces = p.findOnces(st)
			return b.onces
		}
	}
	return nil
}

func (p *source) findOnces(st *types.Struct) map[string]onceFunc {
	bound := map[string]onceFunc{}
	type refusal struct {
		at  ast.Node
		msg string
	}
	refused := map[string]refusal{} // applies to fields that hold a OnceFunc
	p.fieldUses(st, func(v *types.Var, u fieldUse) {
		name := v.Name()
		if u.how == read {
			// A pointer method value takes the address of the field too.
			sel, _ := u.outer[len(u.outer)-1].(*ast.SelectorExpr)
			if s := p.info.Selections[sel]; s != nil && s.Kind() == types.MethodVal {
				if _, ok := s.Obj().(*types.Func).Signature().Recv().Type().Underlying().(*types.Pointer); ok {
					u.how = pointed
				}
			}
		}
		if u.how == cleared {
			refused[name] = refusal{u.at, "assignment clears " + name + "; assign the OnceFunc immediately after initialization"}
		}
		if u.how == pointed {
			refused[name] = refusal{u.at, "assign " + name + " directly; a pointer to it may set another function"}
		}
		if u.how != set {
			return
		}
		// A literal has no variable that holds the world yet.
		if u.outer == nil && p.info.Types[u.value].IsNil() {
			return
		}
		call, ok := ast.Unparen(u.value).(*ast.CallExpr)
		if ok {
			var fn *types.Func
			fn, ok = callee(p.info, call.Fun)
			ok = ok && fn.Pkg() != nil && fn.Pkg().Path() == "sync" && strings.HasPrefix(fn.Name(), "Once")
		}
		if !ok || u.outer == nil {
			refused[name] = refusal{u.at, name + " is assigned a OnceFunc and another function"}
			return
		}
		if _, ok := bound[name]; ok {
			p.fail(u.at, name+" is assigned two OnceFuncs")
		}
		sig, ok := v.Type().Underlying().(*types.Signature)
		if !ok {
			p.fail(u.at, "OnceFunc requires a function field")
		}
		bound[name] = p.onceFunc(st, u, call.Args[0], sig.Results().Len())
	})
	if len(bound) == 0 {
		return nil
	}
	copied := p.copies(st)
	for f := range st.Fields() {
		name := f.Name()
		if bound[name].fn == nil {
			continue
		}
		if copied != nil {
			p.fail(copied, "copy of a world whose "+name+" runs on the original")
		}
		if r, ok := refused[name]; ok {
			p.fail(r.at, r.msg)
		}
	}
	return bound
}

// onceFunc checks that the function that u passes to a OnceFunc uses the
// world that holds the field.
func (p *source) onceFunc(st *types.Struct, u fieldUse, arg ast.Expr, results int) onceFunc {
	b := onceFunc{fn: ast.Unparen(arg), results: results}
	as := u.outer[len(u.outer)-1]
	p.useCode(as)
	switch fn := b.fn.(type) {
	case *ast.FuncLit:
		root, ok := ast.Unparen(u.world).(*ast.Ident)
		if !ok || pointee(p.info.TypeOf(root)).Underlying() != st {
			p.fail(as, "assign the OnceFunc through a variable that holds the world")
		}
		b.root = p.info.Uses[root]
		if n := p.rebound(b.root, u); n != nil {
			p.fail(n, root.Name+" may hold another world when the OnceFunc assigned at "+p.position(as)+" runs; use a separate variable for each world")
		}
		return b
	case *ast.SelectorExpr:
		if m, _ := p.info.Uses[fn.Sel].(*types.Func); m != nil && p.functions[m] != nil && m.Signature().Recv() != nil {
			if !p.sameVar(u.world, fn.X) {
				p.fail(as, "OnceFunc needs a method of the same world; cannot tell that "+types.ExprString(fn.X)+" is "+types.ExprString(u.world))
			}
			return b
		}
	}
	p.fail(as, "OnceFunc needs a function literal or a method of the world")
	return b
}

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
		i, j := p.info.Types[x.Index], p.info.Types[y.Index]
		// An interface map key includes its dynamic type. In particular,
		// i and &i are different keys even when they name the same variable.
		if !types.Identical(i.Type, j.Type) {
			switch pointee(p.info.TypeOf(x.X)).Underlying().(type) {
			case *types.Array, *types.Slice:
				// Integer indices can have different types.
			default:
				return false
			}
		}
		if i.Value != nil && j.Value != nil {
			return constant.Compare(i.Value, token.EQL, j.Value)
		}
		return p.sameIndex(x.Index, y.Index)
	}
	return false
}

// sameIndex compares values. For a recursive pointer type, k and *k
// have the same type but need not be the same map key.
func (p *source) sameIndex(x, y ast.Expr) bool {
	x, y = ast.Unparen(x), ast.Unparen(y)
	switch x := x.(type) {
	case *ast.StarExpr:
		y, ok := y.(*ast.StarExpr)
		return ok && p.sameIndex(x.X, y.X)
	case *ast.UnaryExpr:
		y, ok := y.(*ast.UnaryExpr)
		return ok && x.Op == token.AND && y.Op == token.AND && p.sameIndex(x.X, y.X)
	}
	switch y.(type) {
	case *ast.StarExpr, *ast.UnaryExpr:
		return false
	}
	return p.sameVar(x, y)
}

// holds reports whether a value of type t contains one of st.
func holds(t types.Type, st *types.Struct) bool {
	return !walkValue(t, func(t types.Type) bool { return t.Underlying() != st })
}

// sliceHolds reports whether a slice stores worlds by value. For a type
// parameter, inspect each slice term in its constraint.
func sliceHolds(t types.Type, st *types.Struct) bool {
	if t == nil {
		return false
	}
	return someTerm(t, func(t types.Type) bool {
		sl, ok := t.(*types.Slice)
		return ok && holds(sl.Elem(), st)
	})
}

// someTerm checks the underlying type, including every possible term of a
// type parameter. A term of an intersected constraint may overapproximate it.
func someTerm(t types.Type, matches func(types.Type) bool) bool {
	switch u := t.Underlying().(type) {
	case *types.Interface:
		for e := range u.EmbeddedTypes() {
			if someTerm(e, matches) {
				return true
			}
		}
	case *types.Union:
		for term := range u.Terms() {
			if someTerm(term.Type(), matches) {
				return true
			}
		}
	default:
		return matches(u)
	}
	return false
}

// copies returns a place in the package that may copy a value holding st,
// or nil. The copy keeps the functions and lockers of the original, while a
// plan has only one world. A new value, from a literal or a call, may go
// anywhere. A value in a variable may only be selected from, indexed,
// pointed to or overwritten.
func (p *source) copies(st *types.Struct) (found ast.Node) {
	b := p.bindings[st]
	if b.checked {
		return b.copied
	}
	p.inspect(func(n ast.Node, stack []ast.Node) {
		if found == nil && p.copiesAt(n, stack, st) {
			found = n
		}
	})
	b.copied, b.checked = found, true
	return found
}

// changesFields checks explicit conversions and implicit assignment
// through an unnamed struct with different field objects.
func (p *source) changesFields(n ast.Node, st *types.Struct) bool {
	if call, ok := n.(*ast.CallExpr); ok && p.info.Types[call.Fun].IsType() && len(call.Args) == 1 {
		from, to := p.info.TypeOf(call.Args[0]), p.info.TypeOf(call)
		if from != nil && to != nil && !types.IsInterface(to) && (pointee(from).Underlying() == st) != (pointee(to).Underlying() == st) {
			return true
		}
	}
	x, ok := n.(ast.Expr)
	if !ok || !p.info.Types[x].IsValue() {
		return false
	}
	u, ok := types.Unalias(p.info.TypeOf(x)).(*types.Struct)
	return ok && u != st && types.IdenticalIgnoreTags(u, st)
}

func (p *source) copiesAt(n ast.Node, stack []ast.Node, st *types.Struct) bool {
	if p.changesFields(n, st) {
		return true
	}
	switch n := n.(type) {
	case *ast.FuncType:
		// A return without results copies the named ones.
		return n.Results != nil && slices.ContainsFunc(n.Results.List, func(f *ast.Field) bool {
			t := p.info.TypeOf(f.Type)
			return f.Names != nil && t != nil && holds(t, st)
		})
	case *ast.Ident:
		// A generic function can copy a value of its type argument, but an
		// atomic.Pointer holds the pointer only.
		obj := p.info.Uses[n]
		for t := range p.info.Instances[n].TypeArgs.Types() {
			if holds(t, st) && (obj.Pkg().Path() != "sync/atomic" || obj.Name() != "Pointer") {
				return true
			}
		}
	case *ast.CallExpr:
		if p.builtin(n, "append") || p.builtin(n, "copy") {
			t := p.info.TypeOf(n.Args[0])
			return sliceHolds(t, st)
		}
		if p.info.Types[n.Fun].IsType() && len(n.Args) == 1 {
			break
		}
		return false
	case *ast.SelectorExpr:
		if p.copiesReceiver(n, st) {
			return true
		}
	}
	x, ok := n.(ast.Expr)
	if !ok {
		return false
	}
	t, value := p.info.TypeOf(x), p.info.Types[x].IsValue()
	if t == nil {
		return false
	}
	if _, lit := x.(*ast.CompositeLit); lit || !holds(t, st) {
		return false
	}
	if _, paren := x.(*ast.ParenExpr); paren {
		return false // check the enclosed expression
	}
	x, stack = outerParens(x, stack)
	switch parent := stack[len(stack)-1].(type) {
	case *ast.RangeStmt:
		// Only the array in a key-only range avoids a copy. Either
		// destination, even the first one for channels and iterators,
		// can overwrite a world with the next value.
		return parent.X != x || parent.Value != nil
	case *ast.AssignStmt:
		if !slices.Contains(parent.Rhs, x) {
			// A loop copies the variables it declares for each iteration.
			loop, ok := stack[len(stack)-2].(*ast.ForStmt)
			return ok && loop.Init == parent && parent.Tok == token.DEFINE
		}
	case *ast.SelectorExpr, *ast.IndexExpr, *ast.SliceExpr, *ast.UnaryExpr:
		return false
	case *ast.CallExpr:
		if p.builtin(parent, "len") || p.builtin(parent, "cap") {
			return false
		}
	}
	return value
}

// copiesReceiver reports whether sel selects a method with a value receiver
// that holds st, and gets it from a variable. A temporary has no original
// that the copy could differ from.
func (p *source) copiesReceiver(sel *ast.SelectorExpr, st *types.Struct) bool {
	s := p.info.Selections[sel]
	if s == nil || s.Kind() == types.FieldVal {
		return false
	}
	fn := s.Obj().(*types.Func)
	if types.IsInterface(fn.Signature().Recv().Type()) {
		// The interface can hold a pointer to any type of the package.
		for m := range p.functions {
			if m.Name() == fn.Name() && m.Signature().Recv() != nil && sameArity(m.Signature(), fn.Signature()) && holds(m.Signature().Recv().Type(), st) {
				return true
			}
		}
		return false
	}
	if !holds(fn.Signature().Recv().Type(), st) {
		return false
	}
	if s.Indirect() {
		return true
	}
	if s.Kind() == types.MethodExpr {
		return false // the call passes the receiver as an argument
	}
	switch ast.Unparen(sel.X).(type) {
	case *ast.CompositeLit, *ast.CallExpr:
		return false
	}
	return true
}

// inspect calls visit for each node of the package's source files with its
// ancestors, skipping files that schedgen wrote.
func (p *source) inspect(visit func(n ast.Node, stack []ast.Node)) {
	for _, file := range p.files {
		if !p.generated[file] {
			ast.PreorderStack(file, nil, func(n ast.Node, stack []ast.Node) bool {
				visit(n, stack)
				return true
			})
		}
	}
}

// pointee returns the type that t points to, or t itself.
func pointee(t types.Type) types.Type {
	if ptr, ok := t.Underlying().(*types.Pointer); ok {
		return ptr.Elem()
	}
	return t
}

// rebound returns a statement that may change v after binding the
// function literal, or nil. The closure captures the variable.
func (p *source) rebound(v types.Object, binding fieldUse) (found ast.Node) {
	as := binding.outer[len(binding.outer)-1]
	if _, ok := v.Type().Underlying().(*types.Pointer); !ok {
		return nil
	}
	within := func(pos token.Pos, n ast.Node) bool { return n.Pos() <= pos && pos < n.End() }
	// Both kinds of loop reused their declared variables before Go 1.22.
	lang := p.info.FileVersions[binding.outer[0].(*ast.File)]
	reuse := lang != "" && version.Compare(lang, "go1.22") < 0
	jumps := false // goto can repeat any statement of the function
	p.inspect(func(n ast.Node, stack []ast.Node) {
		if b, ok := n.(*ast.BranchStmt); ok && b.Tok == token.GOTO && len(stack) > 1 && within(as.Pos(), stack[1]) {
			jumps = true
		}
	})
	p.inspect(func(n ast.Node, stack []ast.Node) {
		var writes []ast.Expr
		var returned bool
		switch n := n.(type) {
		case *ast.ReturnStmt:
			returned = len(n.Results) > 0 && p.returnsAnother(v, binding, n, stack)
		case *ast.AssignStmt:
			writes = n.Lhs
		case *ast.RangeStmt:
			writes = []ast.Expr{n.Key, n.Value}
			if reuse && n.Tok == token.DEFINE && within(as.Pos(), n.Body) {
				for _, x := range writes {
					if id, ok := x.(*ast.Ident); ok && p.info.Defs[id] == v {
						found = n
					}
				}
			}
		case *ast.UnaryExpr:
			if n.Op == token.AND {
				writes = []ast.Expr{n.X}
			}
		}
		if !returned && !slices.ContainsFunc(writes, func(x ast.Expr) bool {
			id, ok := ast.Unparen(x).(*ast.Ident)
			return ok && p.info.Uses[id] == v
		}) {
			return
		}
		// A pointer to the variable can outlive the assignment, even
		// when the address was taken before the function was bound.
		_, address := n.(*ast.UnaryExpr)
		again := address || jumps || n.Pos() >= as.Pos()
		for _, outer := range append(stack, n) {
			if within(v.Pos(), outer) {
				// The post statement and the next iteration can write
				// the captured variable despite preceding as in the file.
				if loop, ok := outer.(*ast.ForStmt); ok && reuse && loop.Init != nil && within(v.Pos(), loop.Init) {
					again = true
				}
				continue
			}
			// The variable outlives this node, so it can run again.
			switch outer.(type) {
			case *ast.FuncDecl, *ast.FuncLit:
				again = true
			case *ast.ForStmt, *ast.RangeStmt:
				again = again || within(as.Pos(), outer)
			}
		}
		if again {
			found = n
		}
	})
	return found
}

// returnsAnother checks the implicit assignment to v by an explicit return.
// A nested function assigns its own result slots.
func (p *source) returnsAnother(v types.Object, binding fieldUse, ret *ast.ReturnStmt, stack []ast.Node) bool {
	for _, outer := range slices.Backward(stack) {
		var results *ast.FieldList
		switch fn := outer.(type) {
		case *ast.FuncLit:
			results = fn.Type.Results
		case *ast.FuncDecl:
			results = fn.Type.Results
		default:
			continue
		}
		if results == nil || v.Pos() < results.Pos() || v.Pos() >= results.End() {
			return false
		}
		i := 0
		for _, field := range results.List {
			for _, name := range field.Names {
				if p.info.Defs[name] != v {
					i++
					continue
				}
				if len(ret.Results) != results.NumFields() {
					return true
				}
				x := ast.Unparen(ret.Results[i])
				if id, ok := x.(*ast.Ident); ok && p.info.Uses[id] == v {
					return false
				}
				return !p.info.Types[x].IsNil() || !p.discardsWorld(v, binding, ret, outer)
			}
		}
		return false
	}
	return false
}

// discardsWorld lets a constructor return nil when it discards a fresh world.
// Check that no other use could keep the pointer or the function alive.
func (p *source) discardsWorld(v types.Object, binding fieldUse, ret *ast.ReturnStmt, fn ast.Node) bool {
	local := true
	ast.PreorderStack(fn, nil, func(n ast.Node, stack []ast.Node) bool {
		// Another operand of the same assignment can save v.
		if !local || n == binding.at || n == binding.value {
			return false
		}
		id, ok := n.(*ast.Ident)
		if !ok || p.info.Uses[id] != v {
			return true
		}
		how, value, outer := useOf(id, stack)
		switch parent := outer[len(outer)-1].(type) {
		case *ast.AssignStmt:
			if init, ok := value.(*ast.UnaryExpr); ok && how == set && init.Op == token.AND {
				_, local = init.X.(*ast.CompositeLit)
				return false
			}
		case *ast.SelectorExpr:
			if field, ok := p.info.Uses[parent.Sel].(*types.Var); ok {
				_, local = field.Type().Underlying().(*types.Basic)
				return false
			}
		case *ast.ReturnStmt:
			if parent != ret {
				local = !slices.ContainsFunc(outer[1:], func(n ast.Node) bool { _, ok := n.(*ast.FuncLit); return ok })
				return false
			}
		}
		local = false
		return false
	})
	return local
}
