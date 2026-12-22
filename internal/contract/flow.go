package contract

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"slices"
	"strings"

	"golang.org/x/tools/go/cfg"
)

// place locates an assert: the declaration whose name failures report,
// the body of the innermost function around it, and the statement lists
// that enclose it inside that body, outermost first. flow is the control
// flow of the body, in which mark stands for the assert.
type place struct {
	fn    *ast.FuncDecl
	body  *ast.BlockStmt
	lists []*[]ast.Stmt
	flow  *cfg.CFG
	mark  ast.Stmt
}

// follow builds the control flow of the body around the assert at cm, and
// rejects an assert that control never reaches.
func (r *fileContracts) follow(p *place, cm *ast.Comment) error {
	// An assert is a comment, so the flow graph needs a statement in its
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
			return fmt.Errorf("%s: schedtest:assert after return never runs", pos)
		case *ast.BranchStmt:
			return fmt.Errorf("%s: schedtest:assert after %s never runs", pos, stop.Tok)
		default:
			return fmt.Errorf("%s: schedtest:assert never runs, because control does not get past the statement at %s", pos, r.fs.Position(stop.Pos()))
		}
	}
	return fmt.Errorf("%s: schedtest:assert never runs", pos)
}

// panics reports whether call calls the predeclared panic.
func (c *Rewriter) panics(call *ast.CallExpr) bool {
	id, ok := call.Fun.(*ast.Ident)
	return ok && id.Name == "panic" && c.info.Types[id].IsBuiltin()
}

// lock identifies a mutex inside a function.
type lock struct {
	// name spells the expression of the mutex together with the variables
	// and fields that its identifiers stand for. It is empty when the same
	// expression can name another mutex later.
	name string
	// vars holds the declarations of those variables and fields.
	vars []token.Pos
	// last declares the variable or field that holds the mutex, or a
	// pointer to it when pointer is set. Two names can stand for one mutex
	// when they end in the same field or one of them ends in a pointer.
	last    token.Pos
	pointer bool
	called  bool // a call in the expression can return another mutex each time
}

// mutex returns the lock that sel calls a method of.
func (s *lockFlow) mutex(sel *ast.SelectorExpr) lock {
	l := lock{name: types.ExprString(sel.X), last: s.variable(sel.X)}
	ast.Inspect(sel.X, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.Ident:
			if obj := s.info.Uses[n]; obj != nil {
				l.vars = append(l.vars, obj.Pos())
			}
		case *ast.CallExpr:
			fun := s.info.Types[n.Fun]
			l.called = l.called || !fun.IsType() && !fun.IsBuiltin()
		}
		return true
	})
	t := s.info.TypeOf(sel.X)
	for f := range embedded(s.info.Selections[sel]) {
		l.name += "." + f.Name()
		l.vars = append(l.vars, f.Pos())
		l.last, t = f.Pos(), f.Type()
	}
	switch t.Underlying().(type) {
	case *types.Pointer, *types.Interface:
		l.pointer = true
	}
	l.name = fmt.Sprint(l.name, l.vars)
	if slices.ContainsFunc(l.vars, func(v token.Pos) bool { return s.captured[v] }) {
		l.name = ""
	}
	return l
}

// taken is a lock that the function took on one path. save is the statement
// after which old can be saved, or nil when at, the call that took the
// lock, is no such statement. why says what makes it uncertain that the
// function holds the lock.
type taken struct {
	lock
	read bool // taken by RLock
	at   ast.Node
	save ast.Stmt
	why  string
}

// heldKey identifies the locks a path holds.
func heldKey(held []taken) string {
	var key strings.Builder
	for _, t := range held {
		fmt.Fprintf(&key, " %s/%d@%d", t.name, t.last, t.at.Pos())
	}
	return key.String()
}

// push returns held with t as the most recent lock. One entry without a name
// stands for every such lock taken at the same place, or a loop would never
// stop adding them.
func push(held []taken, t taken) []taken {
	if t.name == "" {
		held = slices.DeleteFunc(slices.Clone(held), func(h taken) bool { return h.name == "" && h.at == t.at && h.last == t.last })
	}
	return append(slices.Clip(held), t)
}

// maxLockPaths bounds the combinations of a block and the locks held there
// that heldLock follows.
const maxLockPaths = 1 << 12

// ownStatement tells how to take a lock that heldLock can follow.
const ownStatement = "take the lock in a statement of its own, in a block around the assert"

// heldLock returns the statement that took the lock the function holds at
// the assert in p, or nil when it holds none. It is the most recent Lock or
// RLock on the way to the assert that no later Unlock or RUnlock released.
// A Wait on a sync.Cond, or a loop that only waits, counts as taking the
// lock, since Wait releases it and takes it again. A deferred unlock
// releases nothing before the function returns.
//
// heldLock follows every path through the flow graph. It reports an error
// when they do not agree on that statement, or when old cannot be saved
// after it. It does not follow function values. A lock or unlock inside one
// that can run before the assert is an error while the value depends on it.
func (c *Rewriter) heldLock(p place, pos token.Pos) (ast.Stmt, error) {
	fail := func(format string, args ...any) (ast.Stmt, error) {
		return nil, fmt.Errorf("%s: old %s", c.fs.Position(pos), fmt.Sprintf(format, args...))
	}
	s := newLockFlow(c, p, pos)

	// The first walk finds the names that each unlock can release, the
	// second one walks with them.
	var ends [][]taken
	for range 2 {
		s.known, s.reach = s.reach, map[ast.Node]map[string]bool{}
		var ok bool
		if ends, ok = s.walk(p); !ok {
			return fail("depends on too many paths through the locks of this function")
		}
	}

	var first taken
	for i, held := range ends {
		var last taken
		if len(held) > 0 {
			last = held[len(held)-1]
		}
		if i == 0 {
			first = last
		}
		if first.at != last.at {
			if first.at == nil || last.why != "" {
				first, last = last, first
			}
			if first.why != "" {
				return fail("depends on which path reached it, because %s", first.why)
			}
			if last.at == nil {
				return fail("depends on which path reached it, because the lock taken at %s is not held on every path", c.fs.Position(first.at.Pos()))
			}
			return fail("depends on which path reached it, because one path took a lock at %s and another at %s", c.fs.Position(first.at.Pos()), c.fs.Position(last.at.Pos()))
		}
	}
	if first.at == nil {
		return nil, nil
	}
	if first.save == nil {
		if first.why == "" {
			first.why = fmt.Sprintf("%s locks or unlocks inside another statement; %s", c.fs.Position(first.at.Pos()), ownStatement)
		}
		return fail("depends on which path reached it, because %s", first.why)
	}
	if jump := jumpOver(p.body, first.save.End(), s.scopes[first.save]); jump != nil {
		return fail("cannot be saved after the lock at %s, because the goto at %s jumps over it", c.fs.Position(first.at.Pos()), c.fs.Position(jump.Pos()))
	}
	return first.save, nil
}

// walk follows every path through the flow graph of p and returns the
// locks held at the assert on each of them. It reports false when there
// are too many paths to follow.
func (s *lockFlow) walk(p place) ([][]taken, bool) {
	type visit struct {
		block *cfg.Block
		held  []taken
	}
	var ends [][]taken
	seen := map[string]bool{}
	work := []visit{{p.flow.Blocks[0], nil}}
	for len(work) > 0 {
		v := work[len(work)-1]
		work = work[:len(work)-1]
		key := fmt.Sprint(v.block.Index, heldKey(v.held))
		if seen[key] {
			continue
		}
		seen[key] = true
		if len(seen) > maxLockPaths {
			return nil, false
		}
		states := [][]taken{v.held}
		if loop := v.block.Stmt; s.waitLoop(v.block) != nil {
			states = s.wait(states, loop, s.stmts[loop])
		}
		if loop, ok := v.block.Stmt.(*ast.RangeStmt); ok && v.block.Kind == cfg.KindRangeBody {
			// The loop can range over a function.
			s.run(loop.X, false, func(sel *ast.SelectorExpr, _ bool) { states = s.apply(states, sel, false) })
			s.assign(states, []ast.Expr{loop.Key, loop.Value})
		}
		for _, n := range v.block.Nodes {
			if n == p.mark {
				ends = append(ends, states...)
				continue
			}
			states = s.step(states, n)
			slices.SortFunc(states, func(a, b []taken) int { return strings.Compare(heldKey(a), heldKey(b)) })
			states = slices.CompactFunc(states, func(a, b []taken) bool { return heldKey(a) == heldKey(b) })
		}
		for _, next := range v.block.Succs {
			for _, held := range states {
				work = append(work, visit{next, held})
			}
		}
	}
	return ends, true
}

// lockFlow applies statements to the locks that a path holds, the most
// recent one last.
type lockFlow struct {
	*funcs
	// stmts maps the selector of a lock call to the call statement in a
	// block around the assert, and a loop there to itself. scopes holds the
	// list each of them stands in.
	stmts  map[ast.Node]ast.Stmt
	scopes map[ast.Stmt][]ast.Stmt
	// idle holds the Waits of the loops that only wait. The end of the
	// loop stands for them.
	idle map[ast.Node]bool
	// reach maps each unlock to the names of the locks that a path holds
	// when it gets there. known is reach of the walk before, or nil in the
	// first walk.
	reach, known map[ast.Node]map[string]bool
	// captured holds the variables that a function literal assigns, which
	// can change whenever something calls it.
	captured map[token.Pos]bool
}

func newLockFlow(c *Rewriter, p place, pos token.Pos) *lockFlow {
	s := &lockFlow{newFuncs(c, p.fn.Body), map[ast.Node]ast.Stmt{}, map[ast.Stmt][]ast.Stmt{}, map[ast.Node]bool{}, nil, nil, map[token.Pos]bool{}}
	for _, list := range p.lists {
		for _, stmt := range *list {
			if stmt.End() > pos {
				break
			}
			inner := unlabeled(stmt)
			s.scopes[inner] = *list
			s.stmts[inner] = inner
			if sel := callee(inner); sel != nil {
				s.stmts[sel] = inner
			}
		}
	}
	for _, b := range p.flow.Blocks {
		if wait := c.waitLoop(b); wait != nil {
			s.idle[wait] = true
		}
	}
	ast.Inspect(p.fn.Body, func(n ast.Node) bool {
		if lit, ok := n.(*ast.FuncLit); ok && (p.body.Pos() < lit.Pos() || lit.End() < p.body.End()) {
			for _, x := range s.assigned(lit.Body) {
				s.captured[s.variable(x)] = true
			}
		}
		return true
	})
	return s
}

// step returns the locks held after n for each of the states before it.
func (s *lockFlow) step(states [][]taken, n ast.Node) [][]taken {
	s.lockCalls(n, false, func(sel *ast.SelectorExpr, direct bool) {
		if !s.idle[sel] {
			states = s.apply(states, sel, direct)
		}
	})
	s.assign(states, s.assigned(n))
	return states
}

// assigned returns the variables, fields and elements that n assigns or
// takes the address of, outside of function literals.
func (s *lockFlow) assigned(n ast.Node) []ast.Expr {
	var out []ast.Expr
	ast.Inspect(n, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncLit:
			return false
		case *ast.AssignStmt:
			out = append(out, n.Lhs...)
		case *ast.IncDecStmt:
			out = append(out, n.X)
		case *ast.RangeStmt:
			out = append(out, n.Key, n.Value)
		case *ast.ValueSpec:
			for _, name := range n.Names {
				out = append(out, name)
			}
		case *ast.UnaryExpr:
			// The address of a struct or array keeps the mutex inside it.
			if n.Op == token.AND && !inPlace(s.info.TypeOf(n.X)) {
				out = append(out, n.X)
			}
		}
		return true
	})
	return out
}

// inPlace reports whether a value of type t holds its fields or elements
// itself.
func inPlace(t types.Type) bool {
	switch t.Underlying().(type) {
	case *types.Struct, *types.Array:
		return true
	}
	return false
}

// assign changes states for an assignment to each of vars. A lock whose name
// mentions one of them stays held, but its name now stands for another
// mutex.
func (s *lockFlow) assign(states [][]taken, vars []ast.Expr) {
	for _, x := range vars {
		v := s.variable(x)
		for i, held := range states {
			var out []taken
			for _, t := range held {
				if slices.Contains(t.vars, v) {
					t.name = ""
				}
				out = push(out, t)
			}
			states[i] = out
		}
	}
}

// apply returns the locks held after a call of the method that sel selects.
// Unless the call is direct, a function value makes it at some point, and
// then the method can have run or not.
func (s *lockFlow) apply(states [][]taken, sel *ast.SelectorExpr, direct bool) [][]taken {
	method, mutex := s.lockMethod(sel), s.mutex(sel)
	if direct && method == "Wait" {
		return s.wait(states, sel, s.stmts[sel])
	}
	t := taken{lock: mutex, read: strings.HasSuffix(method, "RLock"), at: sel}
	if direct {
		t.save = s.stmts[sel]
	} else {
		if strings.HasPrefix(method, "R") {
			t.name = "" // nothing tells how many read locks it leaves
		}
		t.why = fmt.Sprintf("a function value can lock or unlock at %s; %s", s.fs.Position(sel.Pos()), ownStatement)
	}
	var out [][]taken
	for _, held := range states {
		if strings.HasPrefix(method, "Try") {
			out = append(out, held)
		}
		if strings.HasSuffix(method, "Unlock") {
			held = s.release(held, sel, mutex)
		}
		if !direct || !strings.HasSuffix(method, "Unlock") {
			held = take(held, t)
		}
		out = append(out, held)
	}
	return out
}

// take returns the locks held after a call that took t.
func take(held []taken, t taken) []taken {
	var out []taken
	for _, h := range held {
		if h.name != "" && h.name == t.name {
			switch {
			case t.called || t.read && h.read && h.at == t.at:
				// A call can return another mutex, and a loop can take the
				// same read lock any number of times.
				h.name = ""
			case !t.read || !h.read:
				// Lock returned, so nobody held the mutex any more. Only
				// read locks each need an unlock of their own.
				continue
			}
		}
		out = push(out, h)
	}
	return push(out, t)
}

// release returns the locks held after an unlock of mutex at sel. An unlock
// of a mutex that the function does not hold by that name can release a lock
// of the caller, or one that the function holds by another name.
func (s *lockFlow) release(held []taken, sel ast.Node, mutex lock) []taken {
	names := s.reach[sel]
	if names == nil {
		names = map[string]bool{}
		s.reach[sel] = names
	}
	for _, t := range held {
		names[t.name] = true
	}
	for i, t := range slices.Backward(held) {
		if t.name != "" && t.name == mutex.name {
			return slices.Delete(slices.Clone(held), i, i+1)
		}
	}
	var out []taken
	for _, t := range held {
		// An unlock can belong to the lock of that name that another path
		// holds there, as when two ifs test one condition.
		other := s.known == nil || s.known[sel][mutex.name]
		if (t.name == "" || mutex.name == "" || !other) && (t.last == mutex.last || t.pointer || mutex.pointer) {
			why := t.why // a lock that was uncertain before keeps its reason
			if why == "" {
				why = fmt.Sprintf("nothing tells which lock the unlock at %s releases", s.fs.Position(sel.Pos()))
			}
			t = taken{lock: lock{pointer: true}, at: sel, why: why}
		}
		out = push(out, t)
	}
	return out
}

// wait returns the locks held after a Wait at at. It retakes one of the held
// locks or a lock of the caller, and only the sync.Cond knows which one.
func (s *lockFlow) wait(states [][]taken, at ast.Node, save ast.Stmt) [][]taken {
	why := fmt.Sprintf("nothing tells which lock the Wait at %s takes again", s.fs.Position(at.Pos()))
	var out [][]taken
	for _, held := range states {
		out = append(out, push(held, taken{lock: lock{pointer: true}, at: at, save: save, why: why}))
		for i, t := range held {
			t.at, t.save, t.why = at, save, why
			out = append(out, push(slices.Delete(slices.Clone(held), i, i+1), t))
		}
	}
	return out
}

// waitLoop returns the selector of the Wait when b follows a loop with
// nothing else in its body, or nil.
func (c *Rewriter) waitLoop(b *cfg.Block) ast.Node {
	if b.Kind != cfg.KindForDone {
		return nil
	}
	loop := b.Stmt.(*ast.ForStmt)
	if loop.Init != nil || loop.Post != nil || len(loop.Body.List) != 1 {
		return nil
	}
	if sel := callee(loop.Body.List[0]); sel != nil {
		if c.lockMethod(sel) == "Wait" {
			return sel
		}
	}
	return nil
}

// jumpOver returns a goto that would enter the scope of a variable declared
// at pos in list, which Go does not allow, or nil.
func jumpOver(body *ast.BlockStmt, pos token.Pos, list []ast.Stmt) ast.Node {
	labels := map[string]bool{}
	for _, stmt := range list {
		for l, ok := stmt.(*ast.LabeledStmt); ok && l.Pos() >= pos; l, ok = l.Stmt.(*ast.LabeledStmt) {
			labels[l.Label.Name] = true
		}
	}
	var jump ast.Node
	ast.Inspect(body, func(n ast.Node) bool {
		if b, ok := n.(*ast.BranchStmt); ok && b.Tok == token.GOTO && b.Pos() < pos && labels[b.Label.Name] {
			jump = b
		}
		_, lit := n.(*ast.FuncLit)
		return !lit
	})
	return jump
}

// unlabeled returns stmt without its labels.
func unlabeled(stmt ast.Stmt) ast.Stmt {
	for {
		l, ok := stmt.(*ast.LabeledStmt)
		if !ok {
			return stmt
		}
		stmt = l.Stmt
	}
}

// callee returns the selector that stmt calls when stmt is only a call of a
// method, or nil.
func callee(stmt ast.Stmt) *ast.SelectorExpr {
	if expr, ok := stmt.(*ast.ExprStmt); ok {
		if call, ok := ast.Unparen(expr.X).(*ast.CallExpr); ok {
			sel, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
			return sel
		}
	}
	return nil
}
