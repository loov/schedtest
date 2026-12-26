package contract

import (
	"fmt"
	"go/ast"
	"go/types"
	"slices"
	"sort"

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

// clauseBlock reports whether a block holds clauses instead of statements.
func clauseBlock(stack []ast.Node) bool {
	if len(stack) > 0 {
		switch stack[len(stack)-1].(type) {
		case *ast.SwitchStmt, *ast.TypeSwitchStmt, *ast.SelectStmt:
			return true
		}
	}
	return false
}

// buildFlow marks every possible directive position in one function.
// The graph needs a statement there because a directive is a comment.
func (r *fileContracts) buildFlow(body *ast.BlockStmt) {
	if r.live == nil {
		r.live = map[*[]ast.Stmt][]bool{}
	}
	saved := map[*[]ast.Stmt][]ast.Stmt{}
	parens := map[*ast.ExprStmt]ast.Expr{}
	ast.PreorderStack(body, nil, func(n ast.Node, stack []ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncLit:
			return false // a separate control flow graph
		case *ast.BlockStmt:
			if !clauseBlock(stack) {
				saved[&n.List] = n.List
			}
		case *ast.ExprStmt:
			// cfg asks about non-returning calls only for a bare CallExpr.
			if x := ast.Unparen(n.X); x != n.X {
				parens[n], n.X = n.X, x
			}
		case *ast.CaseClause:
			saved[&n.Body] = n.Body
		case *ast.CommClause:
			saved[&n.Body] = n.Body
		}
		return true
	})
	marks := map[*ast.EmptyStmt]*bool{}
	for list, stmts := range saved {
		live := make([]bool, len(stmts)+1)
		r.live[list] = live
		marked := make([]ast.Stmt, 2*len(stmts)+1)
		empty := make([]ast.EmptyStmt, len(live))
		for i := range live {
			mark := &empty[i]
			marks[mark] = &live[i]
			marked[2*i] = mark
			if i < len(stmts) {
				marked[2*i+1] = stmts[i]
			}
		}
		*list = marked
	}
	flow := cfg.New(body, func(call *ast.CallExpr) bool { return !r.panics(call) })
	for list, stmts := range saved {
		*list = stmts
	}
	for stmt, x := range parens {
		stmt.X = x
	}
	for _, b := range flow.Blocks {
		if b.Live {
			for _, n := range b.Nodes {
				if mark, ok := n.(*ast.EmptyStmt); ok && marks[mark] != nil {
					*marks[mark] = true
				}
			}
		}
	}
}

// follow rejects a directive that control never reaches.
func (r *fileContracts) follow(p *place, cm *ast.Comment) error {
	if r.live[&p.body.List] == nil {
		r.buildFlow(p.body)
	}
	pos := r.fs.Position(cm.Slash)
	for i, list := range slices.Backward(p.lists) {
		live := r.live[list]
		n := sort.Search(len(*list), func(j int) bool { return (*list)[j].End() > cm.Slash })
		if live[n] {
			if i == len(p.lists)-1 {
				return nil
			}
			continue
		}
		// Control stops at the statement before the first dead mark.
		for n > 0 && !live[n-1] {
			n--
		}
		if n == 0 {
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
