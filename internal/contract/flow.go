package contract

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/tools/go/cfg"
)

// place locates an assert or a snapshot, which kind names: the declaration
// whose name failures report, the body of the innermost function around it,
// and the statement lists that enclose it inside that body, outermost first.
// flow is the control flow of the body, in which mark stands for the
// directive. scope is the Go scope of the innermost list.
type place struct {
	kind  string
	scope *types.Scope
	fn    *ast.FuncDecl
	body  *ast.BlockStmt
	lists []*[]ast.Stmt
	flow  *cfg.CFG
	mark  ast.Stmt
}

// follow builds the control flow of the body around the directive at cm, and
// rejects one that control never reaches.
func (r *fileContracts) follow(p *place, cm *ast.Comment) error {
	// A directive is a comment, so the flow graph needs a statement in its
	// place. A mark before each earlier statement tells where control stops.
	marks := make([][]ast.Stmt, len(p.lists))
	before := make([]int, len(p.lists))
	saved := make([][]ast.Stmt, len(p.lists))
	for i, list := range p.lists {
		saved[i] = *list
		n := slices.IndexFunc(*list, func(stmt ast.Stmt) bool { return stmt.End() > cm.Slash })
		if n < 0 {
			n = len(*list)
		}
		var marked []ast.Stmt
		for j := range n + 1 {
			mark := &ast.ExprStmt{X: &ast.BadExpr{}}
			marks[i] = append(marks[i], mark)
			marked = append(marked, mark)
			if j < n {
				marked = append(marked, (*list)[j])
			}
		}
		before[i], *list = n, append(marked, (*list)[n:]...)
	}
	last := len(p.lists) - 1
	p.mark = marks[last][before[last]]
	p.flow = cfg.New(p.body, func(call *ast.CallExpr) bool { return !r.panics(call) })
	for i, list := range p.lists {
		*list = saved[i]
	}

	live := map[ast.Node]bool{}
	for _, b := range p.flow.Blocks {
		for _, n := range b.Nodes {
			live[n] = b.Live
		}
	}
	if live[p.mark] {
		return nil
	}
	pos := r.fs.Position(cm.Slash)
	for i, list := range slices.Backward(p.lists) {
		// Control stops at the statement before the first dead mark.
		n := before[i]
		for n > 0 && !live[marks[i][n-1]] {
			n--
		}
		if n == 0 || live[marks[i][n]] {
			continue
		}
		switch stop := (*list)[n-1].(type) {
		case *ast.ReturnStmt:
			return fmt.Errorf("%s: schedtest:%s after return never runs", pos, p.kind)
		case *ast.BranchStmt:
			return fmt.Errorf("%s: schedtest:%s after %s never runs", pos, p.kind, stop.Tok)
		default:
			return fmt.Errorf("%s: schedtest:%s never runs, because control does not get past the statement at %s", pos, p.kind, r.fs.Position(stop.Pos()))
		}
	}
	return fmt.Errorf("%s: schedtest:%s never runs", pos, p.kind)
}

// panics reports whether call calls the predeclared panic.
func (c *Rewriter) panics(call *ast.CallExpr) bool {
	id, ok := call.Fun.(*ast.Ident)
	return ok && id.Name == "panic" && c.info.Types[id].IsBuiltin()
}

// lockSite is a place where the call around it can have taken a lock just
// before, so old values can be saved there.
type lockSite struct {
	// after is the end of the call that can take the lock.
	after token.Pos
	// from and to bound the expression that the saves come in, which can be
	// the missing tag of a switch. Without to, they are a statement at from.
	from, to token.Pos
	// tries says that the expression is the call, and that it is false when
	// it took no lock.
	tries bool
	// alone says that nothing uses the result of the call.
	alone bool
	// where is the place of a lock that need not be one of package sync.
	where string
	saves []lockSave
}

// lockSave saves one old value at a lock.
type lockSave struct {
	number int
	code   string // what to save
	// missing says why there is no value, when code is empty.
	missing string
}

// lockSites returns the places in body, a function with an assert that uses
// old, where the function can have taken a lock.
func (r *fileContracts) lockSites(body *ast.BlockStmt) []*lockSite {
	if sites, ok := r.sites[body]; ok {
		return sites
	}
	var sites []*lockSite
	later := map[*ast.CallExpr]bool{} // the calls of go and defer
	alone := map[*ast.CallExpr]*ast.ExprStmt{}
	// takes adds a site for stmt when it is a call that can take a lock.
	takes := func(stmt ast.Stmt, from, to token.Pos) {
		expr, ok := stmt.(*ast.ExprStmt)
		if !ok {
			return
		}
		call, ok := ast.Unparen(expr.X).(*ast.CallExpr)
		if !ok {
			return
		}
		if r.tells(call) {
			alone[call] = expr
			return
		}
		if can, where := r.takesLock(call); can {
			sites = append(sites, &lockSite{after: call.End(), from: from, to: to, where: where})
		}
	}
	list := func(list []ast.Stmt) {
		for _, stmt := range list {
			for {
				l, ok := stmt.(*ast.LabeledStmt)
				if !ok {
					break
				}
				stmt = l.Stmt
			}
			takes(stmt, stmt.End(), token.NoPos)
		}
	}
	ast.Inspect(body, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncLit:
			return false
		case *ast.BlockStmt:
			list(n.List)
		case *ast.CaseClause:
			list(n.Body)
		case *ast.CommClause:
			list(n.Body)
		case *ast.IfStmt:
			takes(n.Init, n.Cond.Pos(), n.Cond.End())
		case *ast.SwitchStmt:
			if n.Tag != nil {
				takes(n.Init, n.Tag.Pos(), n.Tag.End())
			} else {
				takes(n.Init, n.Body.Lbrace, n.Body.Lbrace)
			}
		case *ast.TypeSwitchStmt:
			var x ast.Expr
			switch assign := n.Assign.(type) {
			case *ast.ExprStmt:
				x = assign.X
			case *ast.AssignStmt:
				x = assign.Rhs[0]
			}
			x = ast.Unparen(x).(*ast.TypeAssertExpr).X
			takes(n.Init, x.Pos(), x.End())
		case *ast.ForStmt:
			for _, stmt := range []ast.Stmt{n.Init, n.Post} {
				if n.Cond != nil {
					takes(stmt, n.Cond.Pos(), n.Cond.End())
				} else {
					takes(stmt, n.Body.Lbrace+1, token.NoPos)
				}
			}
		case *ast.CallExpr:
			if can, where := r.takesLock(n); can && !later[n] && r.tells(n) {
				site := &lockSite{after: n.End(), from: n.Pos(), to: n.End(), tries: true, where: where}
				if stmt := alone[n]; stmt != nil {
					site.alone, site.from, site.to = true, stmt.Pos(), stmt.End()
				}
				sites = append(sites, site)
			}
		case *ast.GoStmt:
			later[n.Call] = true
		case *ast.DeferStmt:
			later[n.Call] = true
		}
		return true
	})
	r.sites[body] = sites
	return sites
}

// tells reports whether call returns a bool, like TryLock does to tell whether
// it took the lock.
func (r *fileContracts) tells(call *ast.CallExpr) bool {
	t := r.info.TypeOf(call)
	return t != nil && types.Identical(t, types.Typ[types.Bool])
}

// takesLock reports whether call can take a lock for the function around it.
// That is a method of a lock, or a function value that can hold one. where is
// the place of the call when it has to take a lock, but the type does not say
// that the lock is a sync.Mutex or sync.RWMutex.
func (r *fileContracts) takesLock(call *ast.CallExpr) (can bool, where string) {
	fun := ast.Unparen(call.Fun)
	if sel, ok := fun.(*ast.SelectorExpr); ok {
		fn, _ := r.info.Uses[sel.Sel].(*types.Func)
		switch name := sel.Sel.Name; name {
		case "Lock", "RLock", "Wait", "TryLock", "TryRLock":
			if fn == nil || r.lockMethod(sel) == "" {
				// An interface can have a part of the methods of a lock.
				return fn == nil || lockSignature(fn), ""
			}
			if fn := fn.FullName(); !strings.HasPrefix(fn, "(*sync.Mutex).") && !strings.HasPrefix(fn, "(*sync.RWMutex).") {
				pos := r.fs.Position(call.Pos())
				where = fmt.Sprintf("%s:%d", filepath.Base(pos.Filename), pos.Line)
			}
			return true, where
		}
	}
	switch fun := fun.(type) {
	case *ast.FuncLit:
		return false, ""
	case *ast.Ident:
		if _, ok := r.info.Uses[fun].(*types.Func); ok {
			return false, ""
		}
	case *ast.SelectorExpr:
		if _, ok := r.info.Uses[fun.Sel].(*types.Func); ok {
			return false, ""
		}
	}
	t := r.info.Types[call.Fun]
	if t.IsType() || t.IsBuiltin() || t.Type == nil {
		return false, ""
	}
	sig, ok := t.Type.Underlying().(*types.Signature)
	if !ok || sig.Params().Len() > 1 || sig.Results().Len() > 1 {
		return false, ""
	}
	if sig.Results().Len() == 1 && !types.Identical(sig.Results().At(0).Type(), types.Typ[types.Bool]) {
		return false, ""
	}
	if sig.Params().Len() == 0 {
		return true, ""
	}
	// A method expression gets the lock as its argument.
	for _, name := range []string{"Lock", "RLock", "TryLock", "TryRLock", "Wait"} {
		if m, _, _ := types.LookupFieldOrMethod(sig.Params().At(0).Type(), true, r.pkg, name); m != nil && lockSignature(m) {
			return true, ""
		}
	}
	return false, ""
}

// saveOlds adds the code of each lock site that saves old values.
func (r *fileContracts) saveOlds() {
	for _, sites := range r.sites {
		for _, s := range sites {
			if len(s.saves) == 0 {
				continue
			}
			var stmts, exprs []string
			for i, save := range s.saves {
				taken := fmt.Sprintf("schedtest_oldTaken(%d, %q, %t)", save.number, s.where, i == len(s.saves)-1)
				s.where = "" // the first call checks it
				store := fmt.Sprintf("schedtest_oldSave(%d, %s)", save.number, save.code)
				if save.code == "" {
					store = fmt.Sprintf("schedtest_oldMissing(%d, %q)", save.number, save.missing)
				}
				stmts = append(stmts, "if "+taken+" { "+store+" };")
				exprs = append(exprs, "(!"+taken+" || "+store+")")
			}
			add := func(at token.Pos, text string) {
				r.inserts = append(r.inserts, insertion{r.tf.Offset(at), 0, text + r.at(at)})
			}
			switch saves := strings.Join(exprs, " && "); {
			case s.tries:
				open := "("
				if s.alone {
					open = "_ = ("
				}
				add(s.from, open)
				add(s.to, " && "+saves+")")
			case s.to.IsValid():
				tag := ""
				if s.from == s.to {
					tag = "true"
				}
				add(s.from, "schedtest_oldThen("+saves+", "+tag)
				add(s.to, ")")
			default:
				add(s.from, ";"+strings.Join(stmts, " "))
			}
		}
	}
}
