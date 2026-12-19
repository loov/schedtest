package schedtest

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/scanner"
	"go/token"
	"go/types"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// Contract directives in doc comments of functions and methods. See
// docs/contracts.md.
const (
	requiresDirective = "//schedtest:requires "
	ensuresDirective  = "//schedtest:ensures "
	assertDirective   = "//schedtest:assert "
)

// contractStubs declares the calls that contract code makes. The
// interpreter runs both as intrinsics. schedtest_contract fails the run
// with the message when the condition is false, naming the caller when
// the last argument is true.
//
// The other stubs read lock state for the methods that contracts can call
// on sync values, see lockStateStubs.
const contractStubs = `
func schedtest_contract(bool, string, bool) {}
func schedtest_contractUnwinding() bool { return false }
func schedtest_Held[T any](*T) bool { return false }
func schedtest_RHeld[T any](*T) bool { return false }
func schedtest_MutexLocked[T any](*T) bool { return false }
func schedtest_RWMutexLocked[T any](*T) bool { return false }
func schedtest_Readers[T any](*T) int { return 0 }
func schedtest_Count[T any](*T) int { return 0 }
func schedtest_Done[T any](*T) bool { return false }
func schedtest_Waiters[T any](*T) int { return 0 }
`

// lockStateStubs maps a sync type and a method that contracts may call on
// it to the stub that the interpreter runs in its place.
var lockStateStubs = map[[2]string]string{
	{"Mutex", "Held"}:      "schedtest_Held",
	{"Mutex", "Locked"}:    "schedtest_MutexLocked",
	{"RWMutex", "Held"}:    "schedtest_Held",
	{"RWMutex", "RHeld"}:   "schedtest_RHeld",
	{"RWMutex", "Locked"}:  "schedtest_RWMutexLocked",
	{"RWMutex", "Readers"}: "schedtest_Readers",
	{"WaitGroup", "Count"}: "schedtest_Count",
	{"Once", "Done"}:       "schedtest_Done",
	{"Cond", "Waiters"}:    "schedtest_Waiters",
}

// hasContracts reports whether a source file may carry a contract.
func hasContracts(src []byte) bool {
	return bytes.Contains(src, []byte(requiresDirective)) || bytes.Contains(src, []byte(ensuresDirective)) ||
		bytes.Contains(src, []byte(assertDirective))
}

// contracts rewrites the contract directives of one package into Go code
// before type checking. The rewrite keeps the line and column of every
// original token, and line directives place contract code at its comment.
type contracts struct {
	fs    *token.FileSet
	pkg   *types.Package // the package checked without its contracts
	count int            // generated functions so far, for unique names
	stubs bool           // contractStubs already added to a file
}

// rewrite returns src with its contracts as Go code. requires becomes a
// check at the start of the body. ensures becomes a deferred method or
// function registered first, so it runs after every other deferred
// call, and it gets the parameters at entry and pointers to the results
// it names. file is src parsed with its comments.
func (c *contracts) rewrite(path string, file *ast.File, src []byte) ([]byte, error) {
	fs := c.fs
	tf := fs.File(file.Pos())
	at := func(p token.Pos) string {
		pos := fs.Position(p)
		return fmt.Sprintf("/*line %s:%d:%d*/", path, pos.Line, pos.Column)
	}
	text := func(n ast.Node) string { return string(src[tf.Offset(n.Pos()):tf.Offset(n.End())]) }

	check := func(cm *ast.Comment, kind, name string, scope token.Pos) (string, ast.Expr, error) {
		expr := strings.TrimSpace(strings.TrimPrefix(cm.Text, "//schedtest:"+kind))
		start := cm.Slash + token.Pos(strings.Index(cm.Text, expr))
		parsed, err := parser.ParseExpr(expr)
		if list, ok := err.(scanner.ErrorList); ok && len(list) > 0 {
			return "", nil, fmt.Errorf("%s: %s: %s", fs.Position(start+token.Pos(list[0].Pos.Column-1)), kind, list[0].Msg)
		} else if err != nil {
			return "", nil, fmt.Errorf("%s: %s: %v", fs.Position(start), kind, err)
		}
		pos := fs.Position(cm.Slash)
		msg := fmt.Sprintf("%s:%d: %s %s %s", filepath.Base(pos.Filename), pos.Line, name, kind, expr)
		code := c.lockState(expr, parsed, start, scope, at)
		return fmt.Sprintf("%sschedtest_contract(%s%s, %s, %t);", at(cm.Slash), at(start), code, strconv.Quote(msg), kind == "requires"), parsed, nil
	}

	attached := map[*ast.Comment]bool{}
	// An insertion replaces cut bytes at offset with text.
	type insertion struct {
		offset, cut int
		text        string
	}
	var inserts []insertion
	var appended strings.Builder
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Doc == nil {
			continue
		}
		var requires, ensures []*ast.Comment
		for _, cm := range fn.Doc.List {
			switch {
			case strings.HasPrefix(cm.Text, requiresDirective):
				requires = append(requires, cm)
			case strings.HasPrefix(cm.Text, ensuresDirective):
				ensures = append(ensures, cm)
			case strings.HasPrefix(cm.Text, assertDirective):
				return nil, fmt.Errorf("%s: schedtest:assert belongs inside a function body", fs.Position(cm.Slash))
			default:
				continue
			}
			attached[cm] = true
		}
		if len(requires)+len(ensures) == 0 {
			continue
		}
		if fn.Body == nil {
			return nil, fmt.Errorf("%s: contract on %s, which has no body", fs.Position(fn.Pos()), fn.Name.Name)
		}
		name := contractName(fn)
		recvName := ""
		if fn.Recv != nil {
			if names := fn.Recv.List[0].Names; len(names) > 0 && names[0].Name != "_" {
				recvName = names[0].Name
			} else if len(ensures) > 0 {
				return nil, fmt.Errorf("%s: name the receiver of %s to use ensures", fs.Position(fn.Pos()), name)
			}
		}
		var body strings.Builder
		for _, cm := range requires {
			stmt, _, err := check(cm, "requires", name, fn.Body.Lbrace)
			if err != nil {
				return nil, err
			}
			body.WriteString(stmt)
		}
		for _, cm := range ensures {
			stmt, expr, err := check(cm, "ensures", name, fn.Body.Lbrace)
			if err != nil {
				return nil, err
			}
			mentioned := map[string]bool{}
			ast.Inspect(expr, func(n ast.Node) bool {
				if id, ok := n.(*ast.Ident); ok {
					mentioned[id.Name] = true
				}
				return true
			})
			var params, args, loads []string
			for _, field := range fn.Type.Params.List {
				typ := field.Type
				typText := text(typ)
				if ell, ok := typ.(*ast.Ellipsis); ok {
					typText = "[]" + text(ell.Elt)
				}
				for _, id := range field.Names {
					if id.Name == "_" {
						continue
					}
					params = append(params, id.Name+" "+typText)
					args = append(args, id.Name)
				}
			}
			if fn.Type.Results != nil {
				for _, field := range fn.Type.Results.List {
					for _, id := range field.Names {
						if id.Name == "_" || !mentioned[id.Name] {
							continue
						}
						params = append(params, id.Name+" *"+text(field.Type))
						args = append(args, "&"+id.Name)
						loads = append(loads, fmt.Sprintf("%[1]s := *%[1]s; _ = %[1]s;", id.Name))
					}
				}
			}
			c.count++
			gen := fmt.Sprintf("schedtest_ensures%d", c.count)
			typeParams, typeArgs := "", ""
			if fn.Type.TypeParams != nil {
				typeParams = text(fn.Type.TypeParams)
				var names []string
				for _, field := range fn.Type.TypeParams.List {
					for _, id := range field.Names {
						names = append(names, id.Name)
					}
				}
				typeArgs = "[" + strings.Join(names, ", ") + "]"
			}
			recv, callee := "", gen+typeArgs
			if fn.Recv != nil {
				recv = "(" + recvName + " " + text(fn.Recv.List[0].Type) + ") "
				callee = recvName + "." + gen
			}
			fmt.Fprintf(&appended, "\nfunc %s%s%s(%s) {\n\tif schedtest_contractUnwinding() { return }\n\t{ %s %s }\n}\n",
				recv, gen, typeParams, strings.Join(params, ", "), strings.Join(loads, " "), stmt)
			fmt.Fprintf(&body, "defer %s(%s);", callee, strings.Join(args, ", "))
		}
		lbrace := fn.Body.Lbrace + 1
		inserts = append(inserts, insertion{tf.Offset(lbrace), 0, body.String() + at(lbrace)})
	}
	for _, group := range file.Comments {
		for _, cm := range group.List {
			if !attached[cm] && (strings.HasPrefix(cm.Text, requiresDirective) || strings.HasPrefix(cm.Text, ensuresDirective)) {
				return nil, fmt.Errorf("%s: %s belongs in the doc comment of a function", fs.Position(cm.Slash), strings.Fields(cm.Text)[0][2:])
			}
			if !strings.HasPrefix(cm.Text, assertDirective) {
				continue
			}
			fn, err := assertPlace(fs, tf, file, src, cm)
			if err != nil {
				return nil, err
			}
			stmt, _, err := check(cm, "assert", contractName(fn), cm.Slash)
			if err != nil {
				return nil, err
			}
			inserts = append(inserts, insertion{tf.Offset(cm.Slash), len(cm.Text), stmt})
		}
	}

	slices.SortFunc(inserts, func(a, b insertion) int { return b.offset - a.offset })
	out := slices.Clone(src)
	for _, in := range inserts {
		out = slices.Replace(out, in.offset, in.offset+in.cut, []byte(in.text)...)
	}
	if !c.stubs {
		c.stubs = true
		appended.WriteString(contractStubs)
	}
	return append(out, appended.String()...), nil
}

// lockState replaces calls of lock state methods in a contract
// expression with their stubs. A call is replaced only when its receiver
// is one of the sync types in lockStateStubs and the type has no real
// method of that name. Other calls stay, so the type checker reports a
// method that does not exist. start is the position of expr in the file
// and scope a position inside the function the contract belongs to.
func (c *contracts) lockState(expr string, parsed ast.Expr, start, scope token.Pos, at func(token.Pos) string) string {
	type edit struct {
		from, to int
		text     string
	}
	var edits []edit
	ast.Inspect(parsed, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) != 0 {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		recv := expr[sel.X.Pos()-1 : sel.X.End()-1]
		tv, err := types.Eval(c.fs, c.pkg, scope, recv)
		if err != nil || tv.Type == nil {
			return true
		}
		t, arg := tv.Type, "&("+recv+")"
		if ptr, ok := t.Underlying().(*types.Pointer); ok {
			t, arg = ptr.Elem(), recv
		}
		named, ok := types.Unalias(t).(*types.Named)
		if !ok || named.Obj().Pkg() == nil || named.Obj().Pkg().Path() != "sync" {
			return true
		}
		stub := lockStateStubs[[2]string{named.Obj().Name(), sel.Sel.Name}]
		if real, _, _ := types.LookupFieldOrMethod(tv.Type, true, c.pkg, sel.Sel.Name); stub == "" || real != nil {
			return true
		}
		end := call.End() - 1
		edits = append(edits, edit{int(call.Pos()) - 1, int(end), stub + "(" + arg + ")" + at(start+end)})
		return false
	})
	for _, e := range slices.Backward(edits) {
		expr = expr[:e.from] + e.text + expr[e.to:]
	}
	return expr
}

// contractName names a function in failure messages, with the type of
// its receiver.
func contractName(fn *ast.FuncDecl) string {
	if fn.Recv == nil {
		return fn.Name.Name
	}
	t := fn.Recv.List[0].Type
	if star, ok := t.(*ast.StarExpr); ok {
		t = star.X
	}
	switch x := t.(type) {
	case *ast.IndexExpr:
		t = x.X
	case *ast.IndexListExpr:
		t = x.X
	}
	if id, ok := t.(*ast.Ident); ok {
		return id.Name + "." + fn.Name.Name
	}
	return fn.Name.Name
}

// assertPlace checks that an assert comment stands where a statement
// can, and returns the function declaration that contains it. The comment
// must be alone on its line, between two statements of a block or case
// clause, and not right after a return or branch, where it could never
// run.
func assertPlace(fs *token.FileSet, tf *token.File, file *ast.File, src []byte, cm *ast.Comment) (*ast.FuncDecl, error) {
	pos := cm.Slash
	var fn *ast.FuncDecl
	for _, decl := range file.Decls {
		if d, ok := decl.(*ast.FuncDecl); ok && d.Body != nil && d.Body.Lbrace < pos && pos < d.Body.Rbrace {
			fn = d
		}
	}
	if fn == nil {
		return nil, fmt.Errorf("%s: schedtest:assert belongs inside a function body", fs.Position(pos))
	}
	line := tf.LineStart(fs.Position(pos).Line)
	if len(bytes.TrimSpace(src[tf.Offset(line):tf.Offset(pos)])) != 0 {
		return nil, fmt.Errorf("%s: schedtest:assert must be on its own line", fs.Position(pos))
	}
	var list []ast.Stmt
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		if n == nil || pos < n.Pos() || n.End() <= pos {
			return false
		}
		block, ok := n.(*ast.BlockStmt)
		if !ok {
			return true
		}
		list = block.List
		// A clause ends at its last statement, but a comment after it up
		// to the next clause still belongs to its body.
		for _, stmt := range block.List {
			switch clause := stmt.(type) {
			case *ast.CaseClause:
				if clause.Colon < pos {
					list = clause.Body
				}
			case *ast.CommClause:
				if clause.Colon < pos {
					list = clause.Body
				}
			}
		}
		return true
	})
	if len(list) > 0 {
		switch list[0].(type) {
		case *ast.CaseClause, *ast.CommClause:
			// Before the first clause of a switch or select.
			return nil, fmt.Errorf("%s: schedtest:assert must be a statement of its own", fs.Position(pos))
		}
	}
	var prev ast.Stmt
	for _, stmt := range list {
		if stmt.Pos() < pos && pos < stmt.End() {
			return nil, fmt.Errorf("%s: schedtest:assert must be a statement of its own", fs.Position(pos))
		}
		if stmt.End() <= pos {
			prev = stmt
		}
	}
	switch prev := prev.(type) {
	case *ast.ReturnStmt:
		return nil, fmt.Errorf("%s: schedtest:assert after return never runs", fs.Position(pos))
	case *ast.BranchStmt:
		return nil, fmt.Errorf("%s: schedtest:assert after %s never runs", fs.Position(pos), prev.Tok)
	}
	return fn, nil
}
