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
	// names holds the paths that lead to the mutex. It is empty when nothing
	// in the function is sure to mean that mutex any more.
	names []path
	// typ is the type of the mutex, and holder the variable or field that is
	// the mutex itself, or "[]" for an element. holder is empty for a mutex
	// that a pointer or interface leads to.
	typ    types.Type
	holder string
}

// mutex returns the lock that sel calls a method of.
func (s *lockFlow) mutex(sel *ast.SelectorExpr) lock {
	x := ast.Unparen(sel.X)
	for {
		addr, ok := x.(*ast.UnaryExpr)
		if !ok || addr.Op != token.AND {
			break
		}
		x = ast.Unparen(addr.X)
	}
	var p path
	l := lock{typ: s.info.TypeOf(x)}
	step := func(through []*types.Var) {
		p, l.typ = s.base(x)
		p = s.fields(p, through)
	}
	if through := slices.Collect(embedded(s.info.Selections[sel])); len(through) > 0 {
		step(through)
		f := through[len(through)-1]
		l.typ, l.holder = f.Type(), key(f.Origin())
		if ptr, ok := l.typ.Underlying().(*types.Pointer); ok {
			p, l.typ, l.holder = p.then("*", s.cell(f)), ptr.Elem(), ""
		} else if types.IsInterface(l.typ) {
			p = p.then("", s.cell(f))
		}
	} else if types.IsInterface(l.typ) {
		p = s.value(x)
	} else {
		if _, ok := l.typ.Underlying().(*types.Pointer); !ok {
			if v := s.target(x); v != nil {
				l.holder = key(v.Origin())
			} else if _, ok := x.(*ast.IndexExpr); ok {
				l.holder = "[]"
			}
		}
		step(nil)
	}
	if p.text != "" {
		l.names = []path{p}
	}
	return l
}

// same returns a name that l and m share. Then both are one mutex.
func (l lock) same(m lock) (path, bool) {
	for _, p := range l.names {
		if slices.ContainsFunc(m.names, func(q path) bool { return p.text == q.text }) {
			return p, true
		}
	}
	return path{}, false
}

// apart reports whether l and m are two mutexes for sure. A mutex of another
// type than those in package sync can stand for any other one.
func (l lock) apart(m lock) bool {
	for _, t := range []types.Type{l.typ, m.typ} {
		if name := syncType(t); name != "sync.Mutex" && name != "sync.RWMutex" {
			return false
		}
	}
	return syncType(l.typ) != syncType(m.typ) || l.holder != "" && m.holder != "" && l.holder != m.holder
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

// uncertain reports whether something can have released t.
func (t taken) uncertain() bool { return t.why != "" && t.save == nil }

// outcome is what a path knows about a condition: how its last test came out.
// It ends when something writes what the condition reads.
type outcome struct {
	cond  path
	holds bool
}

// state is what a path knows when it gets to a statement: the locks it holds,
// the most recent one last, and the conditions it tested.
type state struct {
	held  []taken
	conds []outcome
}

// key identifies the state.
func (st state) key() string {
	var out strings.Builder
	for _, t := range st.held {
		fmt.Fprintf(&out, "%d %t", t.at.Pos(), t.save == nil)
		for _, p := range t.names {
			fmt.Fprintf(&out, " %s", p.text)
		}
		out.WriteByte('\n')
	}
	for _, c := range st.conds {
		fmt.Fprintf(&out, "%s %t\n", c.cond.text, c.holds)
	}
	return out.String()
}

// push returns held with t as the most recent lock. Two locks that nothing
// tells apart become one without a name, which stands for any number of them,
// or a loop would never stop adding locks.
func push(held []taken, t taken) []taken {
	for i, h := range held {
		alike := slices.EqualFunc(h.names, t.names, func(p, q path) bool { return p.text == q.text })
		if alike && h.at == t.at && h.holder == t.holder {
			t.names = nil
			held = slices.Delete(slices.Clone(held), i, i+1)
			break
		}
	}
	return append(slices.Clip(held), t)
}

// maxLockPaths bounds the combinations of a block and the states there that
// heldLock follows.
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
// heldLock follows every path through the flow graph. An unlock releases the
// lock that is sure to have the same mutex. When none is, each lock that
// could have it becomes uncertain. heldLock reports an error when the paths
// do not agree on the statement, when the lock there is uncertain, or when
// old cannot be saved after it. It does not follow function values. A lock or
// unlock inside one that can run before the assert is an error while the
// value depends on it.
func (c *Rewriter) heldLock(p place, pos token.Pos) (ast.Stmt, error) {
	fail := func(format string, args ...any) (ast.Stmt, error) {
		return nil, fmt.Errorf("%s: old %s", c.fs.Position(pos), fmt.Sprintf(format, args...))
	}
	s := newLockFlow(c, p, pos)
	ends, ok := s.walk(p)
	if !ok || len(ends) == 0 {
		// Conditions only rule paths out. Without them there are fewer states,
		// and an assert that no condition lets run has a path again.
		clear(s.branches)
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
		state state
	}
	var ends [][]taken
	seen := map[string]bool{}
	work := []visit{{p.flow.Blocks[0], state{}}}
	for len(work) > 0 {
		v := work[len(work)-1]
		work = work[:len(work)-1]
		at := fmt.Sprint(v.block.Index, " ", v.state.key())
		if seen[at] {
			continue
		}
		seen[at] = true
		if len(seen) > maxLockPaths {
			return nil, false
		}
		states := []state{v.state}
		if loop := v.block.Stmt; s.waitLoop(v.block) != nil {
			states = s.wait(states, loop, s.stmts[loop])
		}
		if loop, ok := v.block.Stmt.(*ast.RangeStmt); ok && v.block.Kind == cfg.KindRangeBody {
			// The loop can range over a function.
			s.run(loop.X, false, func(sel *ast.SelectorExpr, _ bool) { states = s.apply(states, sel, false) })
			ch := change{unknown: iterates(s.info.TypeOf(loop.X))}
			for _, x := range []ast.Expr{loop.Key, loop.Value} {
				if x != nil {
					ch.cells = append(ch.cells, s.stored(x))
				}
			}
			states = s.change(states, ch, nil)
		}
		for _, n := range v.block.Nodes {
			if n == p.mark {
				for _, st := range states {
					ends = append(ends, st.held)
				}
				continue
			}
			states = s.step(states, n)
			slices.SortFunc(states, func(a, b state) int { return strings.Compare(a.key(), b.key()) })
			states = slices.CompactFunc(states, func(a, b state) bool { return a.key() == b.key() })
		}
		for i, next := range v.block.Succs {
			for _, st := range states {
				if st, ok := s.follow(st, v.block, i == 0); ok {
					work = append(work, visit{next, st})
				}
			}
		}
	}
	return ends, true
}

// follow returns st after the condition at the end of b was true or false. It
// reports false when the path tested the same condition before and it came
// out the other way.
func (s *lockFlow) follow(st state, b *cfg.Block, holds bool) (state, bool) {
	if len(b.Succs) != 2 || len(b.Nodes) == 0 {
		return st, true
	}
	c, ok := s.branches[b.Nodes[len(b.Nodes)-1]]
	if !ok {
		return st, true
	}
	c.holds = c.holds == holds
	for _, o := range st.conds {
		if o.cond.text == c.cond.text {
			return st, o.holds == c.holds
		}
	}
	conds := append(slices.Clip(st.conds), c)
	slices.SortFunc(conds, func(a, b outcome) int { return strings.Compare(a.cond.text, b.cond.text) })
	return state{st.held, conds}, true
}

// lockFlow applies statements to the states of a path.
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
	// branches holds the conditions that the function tests more than once,
	// with what they come out as when the expression is true.
	branches map[ast.Node]outcome
	// exposed holds the local variables that other code can write, since a
	// function literal assigns them or something takes their address.
	exposed map[string]bool
	types   []types.Type // see typeID
	changed map[ast.Node]change
}

func newLockFlow(c *Rewriter, p place, pos token.Pos) *lockFlow {
	s := &lockFlow{
		funcs:    newFuncs(c, p.fn.Body),
		stmts:    map[ast.Node]ast.Stmt{},
		scopes:   map[ast.Stmt][]ast.Stmt{},
		idle:     map[ast.Node]bool{},
		branches: map[ast.Node]outcome{},
		exposed:  map[string]bool{},
		changed:  map[ast.Node]change{},
	}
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
	expose := func(x ast.Expr) {
		if v := s.target(x); v != nil && s.cell(v).local {
			s.exposed[key(v)] = true
		}
	}
	tests := map[string]int{}
	test := func(tag, x ast.Expr) {
		if c := s.condition(tag, x); c.cond.text != "" && !c.cond.called {
			s.branches[x] = c
			tests[c.cond.text]++
		}
	}
	ast.Inspect(p.fn.Body, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncLit:
			if p.body.Pos() < n.Pos() || n.End() < p.body.End() {
				for _, w := range c.writes(n.Body, false, map[*ast.FuncDecl]bool{}).cells {
					s.exposed[w.key] = w.key != ""
				}
			}
		case *ast.UnaryExpr:
			if n.Op == token.AND {
				expose(n.X)
			}
		case *ast.SelectorExpr:
			if s.isMethod(n) {
				recv := s.info.Uses[n.Sel].(*types.Func).Signature().Recv().Type()
				_, pointer := recv.Underlying().(*types.Pointer)
				if _, ok := s.info.TypeOf(n.X).Underlying().(*types.Pointer); pointer && !ok {
					expose(n.X)
				}
			}
		case *ast.IfStmt:
			test(nil, n.Cond)
		case *ast.ForStmt:
			if n.Cond != nil {
				test(nil, n.Cond)
			}
		case *ast.SwitchStmt:
			for _, clause := range n.Body.List {
				for _, x := range clause.(*ast.CaseClause).List {
					test(n.Tag, x)
				}
			}
		}
		return true
	})
	for x, c := range s.branches {
		if tests[c.cond.text] < 2 {
			delete(s.branches, x)
		}
	}
	return s
}

// condition returns the condition x, or tag == x in a switch with a tag. x
// and !x are one condition with another outcome, and so are a == b and b != a.
func (s *lockFlow) condition(tag, x ast.Expr) outcome {
	holds := true
	x = ast.Unparen(x)
	for tag == nil {
		not, ok := x.(*ast.UnaryExpr)
		if !ok || not.Op != token.NOT {
			break
		}
		x, holds = ast.Unparen(not.X), !holds
	}
	if cmp, ok := x.(*ast.BinaryExpr); ok && tag == nil && (cmp.Op == token.EQL || cmp.Op == token.NEQ) {
		tag, x, holds = cmp.X, cmp.Y, holds == (cmp.Op == token.EQL)
	}
	if tag == nil {
		return outcome{s.value(x), holds}
	}
	a, b := s.value(tag), s.value(x)
	if a.text > b.text {
		a, b = b, a
	}
	return outcome{a.with(" == ", b), holds}
}

// step returns the states after n for each of the states before it.
func (s *lockFlow) step(states []state, n ast.Node) []state {
	ch, ok := s.changed[n]
	if !ok {
		ch = s.writes(n, false, map[*ast.FuncDecl]bool{})
		s.changed[n] = ch
	}
	locks := false
	s.lockCalls(n, false, func(sel *ast.SelectorExpr, direct bool) {
		if s.idle[sel] {
			return
		}
		if !locks {
			// Other calls in n can come before this one, or after it.
			locks, states = true, s.change(states, ch, nil)
		}
		states = s.apply(states, sel, direct)
	})
	return s.change(states, ch, n)
}

// change returns states after ch. A lock stays held when its name begins to
// mean another mutex. n is the statement that makes the change, or nil.
func (s *lockFlow) change(states []state, ch change, n ast.Node) []state {
	if len(ch.cells) == 0 && !ch.unknown {
		return states
	}
	var out []state
	for _, st := range states {
		var held []taken
		for _, t := range st.held {
			held = push(held, s.rename(t, ch, n))
		}
		out = append(out, state{held, s.forget(st.conds, ch)})
	}
	return out
}

// rename returns t with the names that lead to its mutex after ch.
func (s *lockFlow) rename(t taken, ch change, n ast.Node) taken {
	var names []path
	for _, p := range t.names {
		if !slices.ContainsFunc(p.reads, func(r cell) bool { return s.changes(ch, r) }) {
			names = append(names, p)
		}
		names = append(names, s.renamed(p, n, ch)...)
	}
	slices.SortFunc(names, func(p, q path) int { return strings.Compare(p.text, q.text) })
	t.names = slices.CompactFunc(names, func(p, q path) bool { return p.text == q.text })
	return t
}

// forget returns the outcomes that still hold after ch.
func (s *lockFlow) forget(conds []outcome, ch change) []outcome {
	return slices.DeleteFunc(slices.Clone(conds), func(c outcome) bool {
		return slices.ContainsFunc(c.cond.reads, func(r cell) bool { return s.changes(ch, r) })
	})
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

// apply returns the states after a call of the method that sel selects.
// Unless the call is direct, a function value makes it at some point, and
// then the method can have run or not.
func (s *lockFlow) apply(states []state, sel *ast.SelectorExpr, direct bool) []state {
	method, mutex := s.lockMethod(sel), s.mutex(sel)
	if direct && method == "Wait" {
		return s.wait(states, sel, s.stmts[sel])
	}
	t := taken{lock: mutex, read: strings.HasSuffix(method, "RLock"), at: sel}
	if direct {
		t.save = s.stmts[sel]
	} else {
		if strings.HasPrefix(method, "R") {
			t.names = nil // nothing tells how many read locks it leaves
		}
		t.why = fmt.Sprintf("a function value can lock or unlock at %s; %s", s.fs.Position(sel.Pos()), ownStatement)
	}
	var out []state
	for _, st := range states {
		if strings.HasPrefix(method, "Try") {
			out = append(out, st)
		}
		if strings.HasSuffix(method, "Unlock") {
			st = s.release(st, sel, mutex)
		}
		if !direct || !strings.HasSuffix(method, "Unlock") {
			st.held = take(st.held, t)
		}
		out = append(out, st)
	}
	return out
}

// take returns the locks held after a call that took t.
func take(held []taken, t taken) []taken {
	var out []taken
	for _, h := range held {
		if name, ok := h.same(t.lock); ok {
			switch {
			case name.called || t.read && h.read && h.at == t.at:
				// A call can return another mutex, and a loop can take the
				// same read lock any number of times.
				h.names = nil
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

// release returns the state after an unlock of mutex at sel. When no lock is
// sure to have that mutex, the unlock can release a lock of the caller, or
// one that the function holds by another name.
func (s *lockFlow) release(st state, sel ast.Node, mutex lock) state {
	// Another actor can now change what the released lock guards. Whatever
	// the path to a lock from before reads, something else guards.
	other := change{unknown: true}
	out := state{conds: s.forget(st.conds, other)}
	released, sure := -1, false
	for i, t := range slices.Backward(st.held) {
		if _, ok := t.same(mutex); ok {
			// After an unlock that could be the one of t, this one can
			// release a lock that the function took since.
			released, sure = i, !t.uncertain()
			break
		}
	}
	for i, t := range st.held {
		switch {
		case i == released:
			continue
		case i > released:
			t = s.rename(t, other, nil)
		}
		if !sure && !t.apart(mutex) {
			if t.why == "" { // a lock that was uncertain before keeps its reason
				t.why = fmt.Sprintf("nothing tells which lock the unlock at %s releases", s.fs.Position(sel.Pos()))
			}
			t.at, t.save = sel, nil
		}
		out.held = push(out.held, t)
	}
	return out
}

// wait returns the states after a Wait at at. It retakes one of the held
// locks or a lock of the caller, and only the sync.Cond knows which one.
func (s *lockFlow) wait(states []state, at ast.Node, save ast.Stmt) []state {
	why := fmt.Sprintf("nothing tells which lock the Wait at %s takes again", s.fs.Position(at.Pos()))
	var out []state
	for _, st := range s.change(states, change{unknown: true}, nil) {
		out = append(out, state{push(st.held, taken{at: at, save: save, why: why}), st.conds})
		for i, t := range st.held {
			t.at, t.save, t.why = at, save, why
			out = append(out, state{push(slices.Delete(slices.Clone(st.held), i, i+1), t), st.conds})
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
