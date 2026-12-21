package schedtest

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
func (c *contracts) panics(call *ast.CallExpr) bool {
	id, ok := call.Fun.(*ast.Ident)
	return ok && id.Name == "panic" && c.info.Types[id].IsBuiltin()
}

// taken is a lock that the function took on one path. save is the statement
// after which old can be saved, or nil when at, the call that took the
// lock, is no such statement.
type taken struct {
	mutex string
	at    ast.Node
	save  ast.Stmt
}

// heldKey identifies the locks a path holds.
func heldKey(held []taken) string {
	var key strings.Builder
	for _, t := range held {
		fmt.Fprintf(&key, " %s@%d", t.mutex, t.at.Pos())
	}
	return key.String()
}

// maxLockPaths bounds the combinations of a block and the locks held there
// that heldLock follows.
const maxLockPaths = 1 << 12

// heldLock returns the statement that took the lock the function holds at
// the assert in p, or nil when it holds none. It is the most recent Lock or
// RLock on the way to the assert whose mutex no later Unlock or RUnlock
// released. A Wait on a sync.Cond, or a loop that only waits, counts as
// taking the lock, since Wait releases it and takes it again. A deferred
// unlock releases nothing before the function returns.
//
// heldLock follows every path through the flow graph. It reports an error
// when they do not agree on that statement, or when old cannot be saved
// after it.
func (c *contracts) heldLock(p place, pos token.Pos) (ast.Stmt, error) {
	fail := func(format string, args ...any) (ast.Stmt, error) {
		return nil, fmt.Errorf("%s: old %s", c.fs.Position(pos), fmt.Sprintf(format, args...))
	}
	s := lockFlow{contracts: c, stmts: map[ast.Node]ast.Stmt{}, scopes: map[ast.Stmt][]ast.Stmt{}, idle: map[ast.Node]bool{}}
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
			return fail("depends on too many paths through the locks of this function")
		}
		states := [][]taken{v.held}
		if loop := v.block.Stmt; c.waitLoop(v.block) != nil {
			states = s.wait(states, loop, s.stmts[loop])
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
			if first.at == nil {
				first, last = last, first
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
		return fail("depends on which path reached it, because %s locks or unlocks inside another statement; take the lock in a statement of its own, in a block around the assert", c.fs.Position(first.at.Pos()))
	}
	if jump := jumpOver(p.body, first.save.End(), s.scopes[first.save]); jump != nil {
		return fail("cannot be saved after the lock at %s, because the goto at %s jumps over it", c.fs.Position(first.at.Pos()), c.fs.Position(jump.Pos()))
	}
	return first.save, nil
}

// lockFlow applies statements to the locks that a path holds, the most
// recent one last.
type lockFlow struct {
	*contracts
	// stmts maps the selector of a lock call to the call statement in a
	// block around the assert, and a loop there to itself. scopes holds the
	// list each of them stands in.
	stmts  map[ast.Node]ast.Stmt
	scopes map[ast.Stmt][]ast.Stmt
	// idle holds the Waits of the loops that only wait. The end of the
	// loop stands for them.
	idle map[ast.Node]bool
}

// step returns the locks held after n for each of the states before it.
func (s *lockFlow) step(states [][]taken, n ast.Node) [][]taken {
	called := map[ast.Expr]bool{}
	literals := 0 // literals around the current node that n itself calls
	var stack []bool
	ast.Inspect(n, func(n ast.Node) bool {
		if n == nil {
			if stack[len(stack)-1] {
				literals--
			}
			stack = stack[:len(stack)-1]
			return true
		}
		switch n := n.(type) {
		case *ast.DeferStmt, *ast.GoStmt:
			return false
		case *ast.FuncLit:
			if !called[n] {
				return false
			}
			literals++
		case *ast.CallExpr:
			called[ast.Unparen(n.Fun)] = true
		case *ast.SelectorExpr:
			mutex, method, known := s.lockMethod(n)
			if known && !s.idle[n] {
				if s.info.Selections[n].Kind() != types.MethodVal || !called[n] || literals > 0 {
					// Nothing says when or how often this one runs.
					method = ""
				}
				states = s.apply(states, n, mutex, method)
			}
		}
		_, lit := n.(*ast.FuncLit)
		stack = append(stack, lit)
		return true
	})
	return states
}

// apply returns the locks held after a call of method on mutex. Without a
// method the call can lock or unlock.
func (s *lockFlow) apply(states [][]taken, at ast.Node, mutex, method string) [][]taken {
	if method == "Wait" {
		return s.wait(states, at, s.stmts[at])
	}
	var out [][]taken
	for _, held := range states {
		i := slices.IndexFunc(held, func(t taken) bool { return t.mutex == mutex })
		rest := slices.Clone(held)
		if i >= 0 {
			rest = slices.Delete(rest, i, i+1)
		}
		switch method {
		case "Lock", "RLock":
			out = append(out, append(rest, taken{mutex, at, s.stmts[at]}))
		case "TryLock", "TryRLock":
			out = append(out, held, append(rest, taken{mutex, at, nil}))
		case "Unlock", "RUnlock":
			// A Wait without a Lock before it retook a lock of the caller,
			// and this may be the one.
			if j := slices.IndexFunc(rest, func(t taken) bool { return t.mutex == "" }); i < 0 && j >= 0 {
				rest[j] = taken{"", at, nil}
			}
			out = append(out, rest)
		default:
			out = append(out, append(rest, taken{mutex, at, nil}))
		}
	}
	return out
}

// wait returns the locks held after a Wait at at. It retakes one of the
// held locks, and only the sync.Cond knows which one.
func (s *lockFlow) wait(states [][]taken, at ast.Node, save ast.Stmt) [][]taken {
	var out [][]taken
	for _, held := range states {
		if len(held) == 0 {
			out = append(out, []taken{{"", at, save}})
		}
		for i, t := range held {
			out = append(out, append(slices.Delete(slices.Clone(held), i, i+1), taken{t.mutex, at, save}))
		}
	}
	return out
}

// waitLoop returns the selector of the Wait when b follows a loop with
// nothing else in its body, or nil.
func (c *contracts) waitLoop(b *cfg.Block) ast.Node {
	if b.Kind != cfg.KindForDone {
		return nil
	}
	loop := b.Stmt.(*ast.ForStmt)
	if loop.Init != nil || loop.Post != nil || len(loop.Body.List) != 1 {
		return nil
	}
	if sel := callee(loop.Body.List[0]); sel != nil {
		if _, method, _ := c.lockMethod(sel); method == "Wait" {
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
