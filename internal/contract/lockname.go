package contract

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"slices"
	"strings"
)

// cell is memory that a name reads or that code writes.
type cell struct {
	key    string // the variable or field, or empty for an element or what a pointer leads to
	typ    types.Type
	local  bool // a variable of a function that holds no struct or array
	public bool // code of other packages can write it by name
}

// path is an expression in a form that two expressions share only when they
// mean the same, as long as nothing writes the cells that it reads. The text
// is empty when the expression has no such form.
type path struct {
	text   string
	reads  []cell
	called bool // it calls a function, which can return something else each time
}

// then returns p with more text and the cells that it reads next.
func (p path) then(text string, reads ...cell) path {
	if p.text == "" {
		return path{}
	}
	return path{p.text + text, append(slices.Clip(p.reads), reads...), p.called}
}

// with returns p followed by text and q.
func (p path) with(text string, q path) path {
	if q.text == "" {
		return path{}
	}
	p = p.then(text+q.text, q.reads...)
	p.called = p.called || q.called
	return p
}

// key identifies an object. Two packages can have the same positions.
func key(obj types.Object) string {
	pkg := ""
	if obj.Pkg() != nil {
		pkg = obj.Pkg().Path()
	}
	return fmt.Sprintf("%s.%s@%d", pkg, obj.Name(), obj.Pos())
}

// isShared reports whether v is a field or a variable of a package.
func isShared(v *types.Var) bool {
	return v.IsField() || v.Pkg() != nil && v.Parent() == v.Pkg().Scope()
}

// cell returns the cell of the variable or field v.
func (c *Rewriter) cell(v *types.Var) cell {
	v = v.Origin()
	shared := isShared(v)
	return cell{
		key:   key(v),
		typ:   v.Type(),
		local: !shared && !inPlace(v.Type()),
		// Nothing replaces the mutex of a sync.Cond in use.
		public: shared && v.Exported() && v.Pkg() != nil && v.Pkg().Path() != "sync",
	}
}

// typeID returns a text that only identical types share.
func (s *lockFlow) typeID(t types.Type) string {
	i := slices.IndexFunc(s.types, func(u types.Type) bool { return types.Identical(t, u) })
	if i < 0 {
		i = len(s.types)
		s.types = append(s.types, t)
	}
	return fmt.Sprintf("<%d>", i)
}

// target returns the variable or field that x names, or nil.
func (c *Rewriter) target(x ast.Expr) *types.Var {
	switch x := ast.Unparen(x).(type) {
	case *ast.Ident:
		v, _ := c.info.Uses[x].(*types.Var)
		return v
	case *ast.SelectorExpr:
		v, _ := c.info.Uses[x.Sel].(*types.Var)
		return v
	}
	return nil
}

// stored returns the cell that an assignment to x writes.
func (c *Rewriter) stored(x ast.Expr) cell {
	x = ast.Unparen(x)
	if v := c.target(x); v != nil {
		return c.cell(v)
	}
	if id, ok := x.(*ast.Ident); ok {
		// A new variable. Names of the one from the last iteration end here.
		return cell{key: fmt.Sprintf("%s.%s@%d", c.pkg.Path(), id.Name, id.Pos()), local: true}
	}
	return cell{typ: c.info.TypeOf(x)}
}

// base returns the struct or array that x holds or points to, and its type.
func (s *lockFlow) base(x ast.Expr) (path, types.Type) {
	t := s.info.TypeOf(x)
	if ptr, ok := t.Underlying().(*types.Pointer); ok {
		return s.value(x).then("*"), ptr.Elem()
	}
	return s.place(x), t
}

// fields returns the path of the last of fields, each inside the one before
// it or in what that one points to. p holds the first.
func (s *lockFlow) fields(p path, fields []*types.Var) path {
	for i, f := range fields {
		p = p.then("." + key(f.Origin()))
		if _, ok := f.Type().Underlying().(*types.Pointer); ok && i+1 < len(fields) {
			p = p.then("*", s.cell(f))
		}
	}
	return p
}

// place returns the path of the variable x, without reading it.
func (s *lockFlow) place(x ast.Expr) path {
	switch x := ast.Unparen(x).(type) {
	case *ast.Ident:
		if v := s.target(x); v != nil {
			p := path{text: key(v)}
			if inPlace(v.Type()) && !isShared(v) {
				// In a loop, the name can mean a new variable each time.
				p.reads = []cell{{key: p.text, typ: v.Type(), local: true}}
			}
			return p
		}
	case *ast.StarExpr:
		return s.value(x.X).then("*")
	case *ast.SelectorExpr:
		sel := s.info.Selections[x]
		if sel == nil {
			return s.place(x.Sel)
		}
		if sel.Kind() == types.FieldVal {
			p, _ := s.base(x.X)
			return s.fields(p, append(slices.Collect(embedded(sel)), sel.Obj().(*types.Var)))
		}
	case *ast.IndexExpr:
		var p path
		switch s.info.TypeOf(x.X).Underlying().(type) {
		case *types.Array, *types.Pointer:
			p, _ = s.base(x.X)
		default:
			p = s.value(x.X)
		}
		return p.with("[", s.value(x.Index)).then("]")
	default:
		return s.value(x)
	}
	return path{}
}

// value returns the path of the value of x.
func (s *lockFlow) value(x ast.Expr) path {
	x = ast.Unparen(x)
	tv := s.info.Types[x]
	if tv.Value != nil {
		return path{text: tv.Value.ExactString() + s.typeID(tv.Type)}
	}
	if tv.IsNil() {
		return path{text: "nil"}
	}
	switch x := x.(type) {
	case *ast.Ident, *ast.SelectorExpr, *ast.IndexExpr, *ast.StarExpr:
		if v := s.target(x); v != nil {
			return s.place(x).then("", s.cell(v))
		}
		return s.place(x).then("", cell{typ: tv.Type})
	case *ast.UnaryExpr:
		switch x.Op {
		case token.ARROW:
			return path{}
		case token.AND:
			if _, ok := ast.Unparen(x.X).(*ast.CompositeLit); ok {
				return path{} // a new variable each time
			}
			return path{text: "&("}.with("", s.place(x.X)).then(")")
		}
		return path{text: x.Op.String() + "("}.with("", s.value(x.X)).then(")")
	case *ast.BinaryExpr:
		return path{text: "("}.with("", s.value(x.X)).with(x.Op.String(), s.value(x.Y)).then(")")
	case *ast.TypeAssertExpr:
		if x.Type != nil {
			return s.value(x.X).then(".(" + s.typeID(s.info.TypeOf(x.Type)) + ")")
		}
	case *ast.SliceExpr:
		p := s.value(x.X)
		if _, ok := s.info.TypeOf(x.X).Underlying().(*types.Array); ok {
			p = s.place(x.X)
		}
		for _, part := range []ast.Expr{x.Low, x.High, x.Max} {
			if part == nil {
				p = p.then(":_")
			} else {
				p = p.with(":", s.value(part))
			}
		}
		return p.then("]")
	case *ast.CompositeLit:
		p := path{text: s.typeID(tv.Type) + "{"}
		_, fields := tv.Type.Underlying().(*types.Struct)
		for _, elt := range x.Elts {
			if kv, ok := elt.(*ast.KeyValueExpr); ok {
				if id, ok := kv.Key.(*ast.Ident); ok && fields {
					p = p.then(id.Name)
				} else {
					p = p.with("", s.value(kv.Key))
				}
				p, elt = p.then(":"), kv.Value
			}
			p = p.with("", s.value(elt)).then(",")
		}
		return p.then("}")
	case *ast.CallExpr:
		return s.call(x)
	}
	return path{}
}

// call returns the path of the result of x.
func (s *lockFlow) call(x *ast.CallExpr) path {
	var p path
	fun := s.info.Types[x.Fun]
	switch f := ast.Unparen(x.Fun).(type) {
	case *ast.Ident:
		switch {
		case fun.IsType():
			p.text = s.typeID(fun.Type)
		case fun.IsBuiltin():
			switch s.info.TypeOf(x.Args[0]).Underlying().(type) {
			case *types.Map, *types.Chan:
				return path{} // the length changes without a write of a cell
			}
			if f.Name != "len" && f.Name != "cap" && f.Name != "min" && f.Name != "max" {
				return path{}
			}
			p.text = f.Name
		}
	default:
		if fun.IsType() {
			p.text = s.typeID(fun.Type)
		}
	}
	if p.text == "" {
		p = s.function(x.Fun)
		p.called = true
	}
	p = p.then("(")
	for _, arg := range x.Args {
		p = p.with("", s.value(arg)).then(",")
	}
	return p.then(")")
}

// function returns the path of a function that something calls.
func (s *lockFlow) function(x ast.Expr) path {
	x = ast.Unparen(x)
	of := x
	switch f := x.(type) {
	case *ast.IndexExpr:
		of = ast.Unparen(f.X)
	case *ast.IndexListExpr:
		of = ast.Unparen(f.X)
	}
	name := path{}
	id, _ := of.(*ast.Ident)
	if sel, ok := of.(*ast.SelectorExpr); ok {
		id = sel.Sel
		if s.info.Selections[sel] != nil {
			name, _ = s.base(sel.X)
		}
	}
	if id != nil {
		if fn, ok := s.info.Uses[id].(*types.Func); ok {
			text := key(fn.Origin()) + s.typeID(s.info.TypeOf(x))
			if s.isMethod(of) {
				return name.then("." + text)
			}
			return path{text: text}
		}
	}
	return s.value(x)
}

// isMethod reports whether x selects a method of a value.
func (s *lockFlow) isMethod(x ast.Expr) bool {
	sel, ok := x.(*ast.SelectorExpr)
	return ok && s.info.Selections[sel] != nil && s.info.Selections[sel].Kind() == types.MethodVal
}

// change is what a piece of code can write. When unknown is set, it runs code
// that cannot be told, or lets other actors run.
type change struct {
	cells   []cell
	unknown bool
}

// writes returns what n can change before control goes on. In the body of a
// called function, all of it runs, function literals included.
func (c *Rewriter) writes(n ast.Node, body bool, seen map[*ast.FuncDecl]bool) change {
	var ch change
	store := func(xs ...ast.Expr) {
		for _, x := range xs {
			if x == nil {
				continue
			}
			w := c.stored(x)
			if v := c.target(x); body && w.key != "" && (v == nil || !isShared(v)) {
				continue // a variable of the called function
			}
			ch.cells = append(ch.cells, w)
		}
	}
	add := func(more change) {
		ch.cells, ch.unknown = append(ch.cells, more.cells...), ch.unknown || more.unknown
	}
	var visit func(n ast.Node) bool
	// later visits the function and arguments of a call that runs later.
	later := func(call *ast.CallExpr) bool {
		for _, x := range append([]ast.Expr{call.Fun}, call.Args...) {
			ast.Inspect(x, visit)
		}
		return false
	}
	visit = func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncLit:
			return body
		case *ast.GoStmt:
			return body || later(n.Call)
		case *ast.DeferStmt:
			return body || later(n.Call)
		case *ast.AssignStmt:
			store(n.Lhs...)
		case *ast.IncDecStmt:
			store(n.X)
		case *ast.ValueSpec:
			for _, name := range n.Names {
				store(name)
			}
		case *ast.RangeStmt:
			store(n.Key, n.Value)
			ch.unknown = ch.unknown || iterates(c.info.TypeOf(n.X))
		case *ast.SendStmt:
			ch.unknown = true
		case *ast.UnaryExpr:
			switch {
			case n.Op == token.ARROW:
				ch.unknown = true
			case n.Op == token.AND && !inPlace(c.info.TypeOf(n.X)):
				// The address of a struct or array keeps the mutex inside it.
				store(n.X)
			}
		case *ast.CallExpr:
			add(c.callWrites(n, seen))
		}
		return true
	}
	ast.Inspect(n, visit)
	return ch
}

// iterates reports whether a range over t runs a function or waits for other
// actors.
func iterates(t types.Type) bool {
	switch t.Underlying().(type) {
	case *types.Signature, *types.Chan:
		return true
	}
	return false
}

// callWrites returns what call changes besides writes in its arguments. It
// looks into the functions of the package that are not in seen, or into none
// when seen is nil.
func (c *Rewriter) callWrites(call *ast.CallExpr, seen map[*ast.FuncDecl]bool) change {
	elem := func(x ast.Expr) []cell {
		switch t := c.info.TypeOf(x).Underlying().(type) {
		case interface{ Elem() types.Type }:
			return []cell{{typ: t.Elem()}}
		}
		return nil
	}
	fun := c.info.Types[call.Fun]
	if fun.IsType() {
		return change{}
	}
	x := ast.Unparen(call.Fun)
	switch f := x.(type) {
	case *ast.IndexExpr:
		x = ast.Unparen(f.X)
	case *ast.IndexListExpr:
		x = ast.Unparen(f.X)
	}
	id, _ := x.(*ast.Ident)
	if fun.IsBuiltin() {
		if id != nil && slices.Contains([]string{"append", "copy", "clear", "delete"}, id.Name) {
			return change{cells: elem(call.Args[0])}
		}
		return change{}
	}
	args := call.Args
	if sel, ok := x.(*ast.SelectorExpr); ok {
		id = sel.Sel
		if c.info.Selections[sel] != nil {
			if method := c.lockMethod(sel); method != "" && method != "Wait" {
				return change{} // see lockFlow.release
			}
			args = append(slices.Clip(args), sel.X)
		}
	}
	if fn, ok := c.info.Uses[id].(*types.Func); ok && id != nil {
		if decl := c.declaration(fn); decl != nil {
			if seen == nil || seen[decl] {
				return change{}
			}
			seen[decl] = true
			return c.writes(decl.Body, true, seen)
		}
		if fn.Name() != "Wait" && !slices.ContainsFunc(args, func(x ast.Expr) bool { return !inert(c.info.TypeOf(x)) }) {
			return change{}
		}
	}
	ch := change{unknown: true}
	for _, x := range args {
		ch.cells = append(ch.cells, elem(x)...)
	}
	return ch
}

// inert reports whether a function of another package that gets a value of
// type t cannot use it to change the memory of this package.
func inert(t types.Type) bool {
	if ptr, ok := t.Underlying().(*types.Pointer); ok {
		t = ptr.Elem()
	}
	if b, ok := t.Underlying().(*types.Basic); ok {
		return b.Kind() != types.UnsafePointer
	}
	return slices.Contains([]string{"sync.Mutex", "sync.RWMutex", "sync.WaitGroup", "sync.Cond"}, syncType(t))
}

// declaration returns the declaration of fn when it has a body in this
// package.
func (c *Rewriter) declaration(fn *types.Func) *ast.FuncDecl {
	if fn = fn.Origin(); fn.Pkg() != c.pkg {
		return nil
	}
	if c.decls == nil {
		c.decls = map[token.Pos]*ast.FuncDecl{}
		for _, file := range c.files {
			for _, decl := range file.Decls {
				if decl, ok := decl.(*ast.FuncDecl); ok && decl.Body != nil {
					c.decls[decl.Name.Pos()] = decl
				}
			}
		}
	}
	return c.decls[fn.Pos()]
}

// packageWrites returns every cell that some code of the package writes.
func (c *Rewriter) packageWrites() []cell {
	if c.written == nil {
		c.written = []cell{}
		for _, file := range c.files {
			for _, decl := range file.Decls {
				c.written = append(c.written, c.writes(decl, true, nil).cells...)
			}
		}
	}
	return c.written
}

// changes reports whether ch can change what r holds.
func (s *lockFlow) changes(ch change, r cell) bool {
	writes := func(cells []cell) bool {
		return slices.ContainsFunc(cells, func(w cell) bool { return s.overlap(w, r) })
	}
	return writes(ch.cells) || ch.unknown && (r.public || s.exposed[r.key] || writes(s.packageWrites()))
}

// overlap reports whether a write of w can change r.
func (s *lockFlow) overlap(w, r cell) bool {
	switch {
	case w.key != "" && w.key == r.key:
		return true
	case w.typ == nil, w.local && !s.exposed[w.key], r.local && !s.exposed[r.key]:
		return false
	case w.key != "" && r.key != "" && !inPlace(w.typ) && !inPlace(r.typ):
		return false
	}
	return alike(w.typ, r.typ) || contains(w.typ, r) || contains(r.typ, w)
}

// contains reports whether a struct or array of type t can hold c.
func contains(t types.Type, c cell) bool {
	switch t := t.Underlying().(type) {
	case *types.Struct:
		for f := range t.Fields() {
			if key(f.Origin()) == c.key || c.key == "" && alike(f.Type(), c.typ) || contains(f.Type(), c) {
				return true
			}
		}
	case *types.Array:
		return c.key == "" && alike(t.Elem(), c.typ) || contains(t.Elem(), c)
	}
	return false
}

// alike reports whether t and u can be the same type once their type
// parameters are known.
func alike(t, u types.Type) bool {
	t, u = types.Unalias(t), types.Unalias(u)
	if _, ok := t.(*types.TypeParam); ok {
		return true
	}
	if _, ok := u.(*types.TypeParam); ok {
		return true
	}
	if t, ok := t.(*types.Pointer); ok {
		if u, ok := u.(*types.Pointer); ok {
			return alike(t.Elem(), u.Elem())
		}
	}
	if t, ok := t.(*types.Named); ok && t.TypeArgs().Len() > 0 {
		if u, ok := u.(*types.Named); ok {
			return t.Origin() == u.Origin()
		}
	}
	return types.Identical(t, u)
}

// renamed returns the paths that a path of the function also has once n, which
// assigns pointers, has run. After next := q.next, the mutex q.next.mu is also
// next.mu. ch is what n writes.
func (s *lockFlow) renamed(p path, n ast.Node, ch change) []path {
	var targets, values []ast.Expr
	switch n := n.(type) {
	case *ast.AssignStmt:
		if n.Tok == token.ASSIGN || n.Tok == token.DEFINE {
			targets, values = n.Lhs, n.Rhs
		}
	case *ast.ValueSpec:
		for _, name := range n.Names {
			targets = append(targets, name)
		}
		values = n.Values
	}
	if len(targets) != len(values) || ch.unknown {
		return nil
	}
	var out []path
	for i, x := range targets {
		from, to := s.copied(x, values[i])
		if from.text == "" || from.called || to.text == "" || to.called {
			continue
		}
		rest, ok := strings.CutPrefix(p.text, from.text)
		if !ok || rest != "" && !strings.ContainsRune("*.[", rune(rest[0])) {
			continue
		}
		// The new path must not read what n writes, except for x itself.
		last := len(to.reads) - 1
		tail := p.reads[len(from.reads):]
		w := s.stored(x)
		if slices.ContainsFunc(slices.Concat(to.reads[:last], tail), func(r cell) bool { return s.changes(ch, r) }) ||
			slices.ContainsFunc(ch.cells, func(o cell) bool { return o != w && s.overlap(o, w) }) {
			continue
		}
		out = append(out, path{to.text + rest, slices.Concat(to.reads, tail), p.called})
	}
	return out
}

// copied returns the path of the pointer y, and the one that means the same
// after an assignment of y to x. Both are empty for a value that points to
// nothing.
func (s *lockFlow) copied(x, y ast.Expr) (from, to path) {
	y = ast.Unparen(y)
	t := s.info.TypeOf(y)
	if t == nil {
		return path{}, path{} // x := y.(type)
	}
	pointee := ""
	if addr, ok := y.(*ast.UnaryExpr); ok && addr.Op == token.AND {
		from, pointee = s.place(addr.X), "*"
	} else {
		switch t.Underlying().(type) {
		case *types.Pointer, *types.Slice, *types.Map, *types.Interface:
			from = s.value(y)
		}
	}
	w := s.stored(x)
	if w.key != "" && w.typ == nil { // a new variable
		return from, path{text: w.key + pointee, reads: []cell{{key: w.key, typ: t, local: true}}}
	}
	if types.IsInterface(w.typ) != types.IsInterface(t) {
		return path{}, path{}
	}
	return from, s.place(x).then(pointee, w)
}
