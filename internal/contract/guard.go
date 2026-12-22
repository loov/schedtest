package contract

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/types"
	"slices"
	"strings"

	"github.com/loov/schedtest/internal/gosource"
)

// unguarded rejects an ensures of a function that releases a lock when
// the condition reads a field that a lock guards. The check runs after
// the release, so another actor may be in the middle of changing the
// field. A function that never unlocks, such as a helper whose caller
// holds the lock, keeps it held across the check.
func (c *Rewriter) unguarded(fn *ast.FuncDecl, cm *ast.Comment) error {
	var unlock ast.Node
	newFuncs(c, fn.Body).lockCalls(fn.Body, true, func(sel *ast.SelectorExpr, _ bool) {
		if unlock == nil && strings.HasSuffix(c.lockMethod(sel), "Unlock") {
			unlock = sel
		}
	})
	if unlock == nil {
		return nil
	}
	if c.guarded == nil {
		c.guarded = c.guardedFields()
	}
	// Type the condition again on its own to learn which fields it reads.
	_, text, _ := gosource.Directive(cm.Text)
	expr, err := parser.ParseExpr(c.plain(text, scope{pos: fn.Body.Lbrace, old: true}))
	if err != nil {
		return fmt.Errorf("%s: ensures: %v", c.fs.Position(cm.Slash), err)
	}
	info := &types.Info{Types: map[ast.Expr]types.TypeAndValue{}, Selections: map[*ast.SelectorExpr]*types.Selection{}}
	if err := types.CheckExpr(c.fs, c.pkg, fn.Body.Lbrace, expr, info); err != nil {
		if te, ok := errors.AsType[types.Error](err); ok {
			return fmt.Errorf("%s: ensures: %s", c.fs.Position(cm.Slash), te.Msg)
		}
		return fmt.Errorf("%s: ensures: %v", c.fs.Position(cm.Slash), err)
	}
	var read ast.Expr
	part := map[ast.Expr]bool{} // selectors of a value that a longer one reads from
	ast.Inspect(expr, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if !ok || part[sel] {
			return true
		}
		if s := info.Selections[sel]; s != nil && s.Kind() == types.FieldVal {
			// A struct or array on the way holds the field. A pointer, slice
			// or map only leads to it, so the expression reads that too.
			for x := sel.X; x != nil && inPlace(info.TypeOf(x)); {
				switch e := x.(type) {
				case *ast.ParenExpr:
					x = e.X
				case *ast.IndexExpr:
					x = e.X
				case *ast.SelectorExpr:
					part[e] = true
					x = e.X
				default:
					x = nil
				}
			}
		}
		paths := readPaths(info, sel)
		for _, written := range c.guarded {
			for _, path := range paths {
				// Either one can contain the other.
				if n := min(len(path), len(written)); read == nil && slices.Equal(path[:n], written[:n]) {
					read = sel
				}
			}
		}
		return true
	})
	if read != nil {
		return fmt.Errorf("%s: ensures reads %s after %s unlocks at %s, and a lock guards it; check it with an assert inside the critical section or an invariant", c.fs.Position(cm.Slash), types.ExprString(read), fn.Name.Name, c.fs.Position(unlock.Pos()))
	}
	return nil
}

// guardedFields finds the fields that a lock guards: fields that some
// assignment in the package writes and whose struct also holds a
// sync.Mutex or sync.RWMutex, see guardedPath. A field set only by
// composite literals does not change after construction and needs no
// guard.
func (c *Rewriter) guardedFields() [][]*types.Var {
	guarded := [][]*types.Var{}
	mark := func(x ast.Expr) {
		if path := guardedPath(c.info, x, 0); path != nil {
			guarded = append(guarded, path)
		}
	}
	for _, file := range c.files {
		ast.Inspect(file, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.AssignStmt:
				for _, x := range n.Lhs {
					mark(x)
				}
			case *ast.IncDecStmt:
				mark(n.X)
			case *ast.RangeStmt:
				mark(n.Key)
				mark(n.Value)
			}
			return true
		})
	}
	return guarded
}

// readPaths returns the guarded paths of the memory that reading sel
// loads: the field itself and each embedded pointer that leads to it.
func readPaths(info *types.Info, sel *ast.SelectorExpr) [][]*types.Var {
	s := info.Selections[sel]
	if s == nil || s.Kind() != types.FieldVal {
		return nil
	}
	var paths [][]*types.Var
	for skip := range s.Index() {
		path := guardedPath(info, sel, skip)
		if path == nil {
			continue
		}
		if _, ok := path[len(path)-1].Type().Underlying().(*types.Pointer); ok || skip == 0 {
			paths = append(paths, path)
		}
	}
	return paths
}

// guardedPath returns the fields that lead from a struct with a mutex to
// the memory x names, outermost first. In c.stats.n, where only c holds a
// mutex, they are stats and n. It returns nil when no enclosing struct
// value holds a mutex, since a pointer on the way leads to memory that
// another lock may guard. It leaves out the last skip fields that a
// selector x names or passes through.
func guardedPath(info *types.Info, x ast.Expr, skip int) []*types.Var {
	var path []*types.Var
	for {
		switch e := x.(type) {
		case *ast.ParenExpr:
			x = e.X
		case *ast.StarExpr:
			if path != nil {
				return nil
			}
			x = e.X
		case *ast.IndexExpr:
			if path != nil {
				if _, ok := info.TypeOf(e.X).Underlying().(*types.Array); !ok {
					return nil
				}
			}
			x = e.X
		case *ast.SelectorExpr:
			s := info.Selections[e]
			if s == nil || s.Kind() != types.FieldVal {
				return nil
			}
			// The selector can pass through embedded fields.
			var owners []*types.Struct
			var fields []*types.Var
			t := s.Recv()
			pointer := false
			index := s.Index()[:len(s.Index())-skip]
			skip = 0
			for _, i := range index {
				if ptr, ok := t.Underlying().(*types.Pointer); ok {
					t, pointer = ptr.Elem(), true
					owners, fields = nil, nil
				}
				st, ok := t.Underlying().(*types.Struct)
				if !ok {
					return nil
				}
				owners, fields = append(owners, st), append(fields, st.Field(i).Origin())
				t = st.Field(i).Type()
			}
			for i, st := range slices.Backward(owners) {
				if holdsMutex(st) {
					return append(fields[i:], path...)
				}
			}
			if pointer {
				return nil
			}
			path = append(fields, path...)
			x = e.X
		default:
			return nil
		}
	}
}

// holdsMutex reports whether a field of st is a mutex or a pointer to one.
// Like lockMethod, it counts a sync.Locker and a type of the program with
// its methods. A field that points to a struct with an embedded mutex is not
// a mutex of st but leads to another object, unless st embeds it too.
func holdsMutex(st *types.Struct) bool {
	for f := range st.Fields() {
		t := f.Type()
		ptr, pointer := types.Unalias(t).(*types.Pointer)
		if pointer {
			t = ptr.Elem()
		}
		switch syncType(t) {
		case "sync.Mutex", "sync.RWMutex", "sync.Locker":
			return true
		}
		own := func(name string) bool {
			method, index, _ := types.LookupFieldOrMethod(t, true, nil, name)
			return method != nil && lockSignature(method) && (len(index) == 1 || !pointer || f.Embedded())
		}
		if own("Lock") && own("Unlock") {
			return true
		}
	}
	return false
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
