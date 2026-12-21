package schedtest

import (
	"fmt"
	"go/ast"
	"slices"

	"golang.org/x/tools/go/cfg"
)

// place locates an assert: the declaration whose name failures report,
// the body of the innermost function around it, and the statement lists
// that enclose it inside that body, outermost first. flow is the control
// flow of the body, in which mark stands for the assert.
type place struct {
	fn     *ast.FuncDecl
	body   *ast.BlockStmt
	lists  []*[]ast.Stmt
	levels []level
	flow   *cfg.CFG
	mark   ast.Stmt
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
