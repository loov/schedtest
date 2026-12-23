package contract

import (
	"fmt"
	"go/ast"
	"go/types"
	"slices"

	"golang.org/x/tools/go/cfg"
)

// place locates an assert or a snapshot, which kind names: the declaration
// whose name failures report, the body of the innermost function around it,
// and the statement lists that enclose it inside that body, outermost first.
// scope is the Go scope of the innermost list.
type place struct {
	kind  string
	scope *types.Scope
	fn    *ast.FuncDecl
	body  *ast.BlockStmt
	lists []*[]ast.Stmt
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
	own := marks[last][before[last]]
	flow := cfg.New(p.body, func(call *ast.CallExpr) bool { return !r.panics(call) })
	for i, list := range p.lists {
		*list = saved[i]
	}

	live := map[ast.Node]bool{}
	for _, b := range flow.Blocks {
		for _, n := range b.Nodes {
			live[n] = b.Live
		}
	}
	if live[own] {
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
	id, ok := ast.Unparen(call.Fun).(*ast.Ident)
	return ok && c.info.Uses[id] == types.Universe.Lookup("panic")
}
