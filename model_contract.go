package schedtest

import (
	"bytes"
	"errors"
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
	"unicode"
	"unicode/utf8"

	"github.com/loov/schedtest/internal/gosource"
	"golang.org/x/tools/go/ssa"
)

// contractKind returns the kind of contract a comment holds, or an empty
// string. requires and ensures stand in the doc comment of a function,
// invariant in that of a type, assert on a line of its own inside a
// function body, and lockorder anywhere at package level. See
// docs/contracts.md.
func contractKind(cm *ast.Comment) string {
	switch name, _, _ := gosource.Directive(cm.Text); name {
	case "requires", "ensures", "assert", "invariant", "lockorder":
		return name
	}
	return ""
}

// invariantMethod names the method that checks the invariants of a type.
const invariantMethod = "schedtest_invariant"

// contractStubs declares the calls that contract code makes. The
// interpreter runs both as intrinsics. schedtest_contract fails the run
// with the message when the condition is false, naming the caller when
// the last argument is true.
//
// A contract runs between schedtest_contractBegin and either
// schedtest_contract or schedtest_contractEnd. In between it cannot change
// the program, see Executor.contract. schedtest_contractBegin returns false
// inside another contract, which leaves the inner one out, and
// schedtest_contractEnd takes its result.
//
// The other stubs read lock state for the methods that contracts can call
// on sync values, see lockStateStubs.
const contractStubs = `
func schedtest_contract(bool, string, bool) {}
func schedtest_contractUnwinding() bool { return false }
func schedtest_contractBegin() bool { return true }
func schedtest_contractEnd(bool) {}
func schedtest_Held[T any](*T) bool { return false }
func schedtest_RHeld[T any](*T) bool { return false }
func schedtest_MutexLocked[T any](*T) bool { return false }
func schedtest_RWMutexLocked[T any](*T) bool { return false }
func schedtest_Readers[T any](*T) int { return 0 }
func schedtest_Count[T any](*T) int { return 0 }
func schedtest_Done[T any](*T) bool { return false }
func schedtest_Waiters[T any](*T) int { return 0 }
func schedtest_lockBefore(string, string, string, string, string) {}
func schedtest_lockBy(string, string, string, string) {}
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

// hasContracts reports whether a file parsed with its comments carries a
// contract.
func hasContracts(file *ast.File) bool {
	return slices.ContainsFunc(file.Comments, func(group *ast.CommentGroup) bool {
		return slices.ContainsFunc(group.List, func(cm *ast.Comment) bool { return contractKind(cm) != "" })
	})
}

// contracts rewrites the contract directives of one package into Go code
// before type checking. The rewrite keeps the line and column of every
// original token, and line directives place contract code at its comment.
type contracts struct {
	fs    *token.FileSet
	pkg   *types.Package // the package checked without its contracts
	info  *types.Info    // types and selections from that check
	files []*ast.File    // the files of that check
	// guarded holds the fields that a lock guards, see guardedFields.
	guarded [][]*types.Var
	count   int // generated functions so far, for unique names
	olds    int // saved old values so far, for unique names
	// recv replaces a receiver name with an expression of its type while
	// typing lock state receivers. An invariant's receiver exists in no
	// scope of the package checked without contracts.
	recv  [2]string
	stubs bool // contractStubs already added to a file
}

// insertion replaces cut bytes of a file at offset with text.
type insertion struct {
	offset, cut int
	text        string
}

// fileContracts rewrites the contracts of one file.
type fileContracts struct {
	*contracts
	tf   *token.File
	file *ast.File
	src  []byte
	// attached marks the comments whose place in a doc comment is right.
	attached map[*ast.Comment]bool
	inserts  []insertion
	appended strings.Builder // declarations for the end of the file
}

// rewrite returns src with its contracts as Go code. file is src parsed
// with its comments.
func (c *contracts) rewrite(file *ast.File, src []byte) ([]byte, error) {
	r := &fileContracts{contracts: c, tf: c.fs.File(file.Pos()), file: file, src: src, attached: map[*ast.Comment]bool{}}
	for _, decl := range file.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Doc != nil {
			if err := r.function(fn); err != nil {
				return nil, err
			}
		}
	}
	for _, decl := range file.Decls {
		if gd, ok := decl.(*ast.GenDecl); ok && gd.Tok == token.TYPE {
			for _, spec := range gd.Specs {
				if err := r.invariant(gd, spec.(*ast.TypeSpec)); err != nil {
					return nil, err
				}
			}
		}
	}
	var orders strings.Builder
	for _, group := range file.Comments {
		for _, cm := range group.List {
			switch kind := contractKind(cm); kind {
			case "lockorder":
				for _, decl := range file.Decls {
					if fn, ok := decl.(*ast.FuncDecl); ok && fn.Pos() <= cm.Slash && cm.Slash < fn.End() {
						return nil, fmt.Errorf("%s: schedtest:lockorder belongs at package level", c.fs.Position(cm.Slash))
					}
				}
				calls, err := c.lockOrder(cm)
				if err != nil {
					return nil, err
				}
				orders.WriteString(calls)
			case "invariant":
				if !r.attached[cm] {
					return nil, fmt.Errorf("%s: schedtest:invariant belongs in the doc comment of a type", c.fs.Position(cm.Slash))
				}
			case "requires", "ensures":
				if !r.attached[cm] {
					return nil, fmt.Errorf("%s: schedtest:%s belongs in the doc comment of a function", c.fs.Position(cm.Slash), kind)
				}
			case "assert":
				if err := r.assert(cm); err != nil {
					return nil, err
				}
			}
		}
	}
	if orders.Len() > 0 {
		// Nothing calls this function. Analysis reads the declared order
		// from the constant arguments of its calls.
		c.count++
		fmt.Fprintf(&r.appended, "\nfunc schedtest_lockorder%d() {\n%s}\n", c.count, orders.String())
	}
	slices.SortFunc(r.inserts, func(a, b insertion) int { return b.offset - a.offset })
	out := slices.Clone(src)
	for _, in := range r.inserts {
		out = slices.Replace(out, in.offset, in.offset+in.cut, []byte(in.text)...)
	}
	if !c.stubs {
		c.stubs = true
		r.appended.WriteString(contractStubs)
	}
	return append(out, r.appended.String()...), nil
}

// at returns a line directive that places the code after it at p.
func (r *fileContracts) at(p token.Pos) string {
	pos := r.fs.Position(p)
	if pos.Column == 0 {
		// A //line comment without a column hides it.
		return fmt.Sprintf("/*line %s:%d*/", pos.Filename, pos.Line)
	}
	return fmt.Sprintf("/*line %s:%d:%d*/", pos.Filename, pos.Line, pos.Column)
}

// text returns the source of n.
func (r *fileContracts) text(n ast.Node) string {
	return string(r.src[r.tf.Offset(n.Pos()):r.tf.Offset(n.End())])
}

// check turns the contract in cm into a statement that fails the run when
// it does not hold, and returns its expression too. name is the function
// or type that failures report, and scope is a position inside it.
func (r *fileContracts) check(cm *ast.Comment, kind, name string, scope token.Pos, old oldFunc) (string, ast.Expr, error) {
	_, expr, _ := gosource.Directive(cm.Text)
	prefix := len("//schedtest:" + kind)
	start := cm.Slash + token.Pos(prefix+strings.Index(cm.Text[prefix:], expr))
	parsed, err := parser.ParseExpr(expr)
	if list, ok := errors.AsType[scanner.ErrorList](err); ok && len(list) > 0 {
		return "", nil, fmt.Errorf("%s: %s: %s", r.fs.Position(start+token.Pos(list[0].Pos.Column-1)), kind, list[0].Msg)
	} else if err != nil {
		return "", nil, fmt.Errorf("%s: %s: %v", r.fs.Position(start), kind, err)
	}
	// ParseExpr skips a comment after the expression, which would
	// hide the code generated after it.
	expr = expr[:parsed.End()-1]
	pos := r.fs.Position(cm.Slash)
	msg := fmt.Sprintf("%s:%d: %s %s %s", filepath.Base(pos.Filename), pos.Line, name, kind, expr)
	code, err := r.code(expr, parsed, start, scope, r.at, old)
	if err != nil {
		return "", nil, err
	}
	if kind != "invariant" {
		msg = kind + " failed at " + msg
	}
	stmt := fmt.Sprintf("%sschedtest_contract(%s%s, %s, %t);", r.at(cm.Slash), r.at(start), code, strconv.Quote(msg), kind == "requires")
	if kind == "requires" || kind == "assert" {
		stmt = fmt.Sprintf("%sif schedtest_contractBegin() { %s };", r.at(cm.Slash), stmt)
	}
	return stmt, parsed, nil
}

// function rewrites the requires and ensures directives of fn into code
// at the start of its body.
func (r *fileContracts) function(fn *ast.FuncDecl) error {
	var requires, ensures []*ast.Comment
	for _, cm := range fn.Doc.List {
		switch contractKind(cm) {
		case "requires":
			requires = append(requires, cm)
		case "ensures":
			ensures = append(ensures, cm)
		case "assert":
			return fmt.Errorf("%s: schedtest:assert belongs inside a function body", r.fs.Position(cm.Slash))
		case "invariant":
			return fmt.Errorf("%s: schedtest:invariant belongs in the doc comment of a type", r.fs.Position(cm.Slash))
		default:
			continue
		}
		r.attached[cm] = true
	}
	if len(requires)+len(ensures) == 0 {
		return nil
	}
	if fn.Body == nil {
		return fmt.Errorf("%s: contract on %s, which has no body", r.fs.Position(fn.Pos()), fn.Name.Name)
	}
	name := contractName(fn)
	recvName := ""
	if fn.Recv != nil {
		if names := fn.Recv.List[0].Names; len(names) > 0 && names[0].Name != "_" {
			recvName = names[0].Name
		} else if len(ensures) > 0 {
			return fmt.Errorf("%s: name the receiver of %s to use ensures", r.fs.Position(fn.Pos()), name)
		}
	}
	var body strings.Builder
	for _, cm := range requires {
		stmt, _, err := r.check(cm, "requires", name, fn.Body.Lbrace, nil)
		if err != nil {
			return err
		}
		body.WriteString(stmt)
	}
	for _, cm := range ensures {
		stmt, err := r.ensures(fn, cm, name, recvName)
		if err != nil {
			return err
		}
		body.WriteString(stmt)
	}
	lbrace := fn.Body.Lbrace + 1
	r.inserts = append(r.inserts, insertion{r.tf.Offset(lbrace), 0, body.String() + r.at(lbrace)})
	return nil
}

// ensures turns an ensures directive into a deferred method or function
// that the caller registers first, so it runs after every other deferred
// call. It gets the parameters at entry and pointers to the results it
// names. recvName is the name of the receiver, if any.
func (r *fileContracts) ensures(fn *ast.FuncDecl, cm *ast.Comment, name, recvName string) (string, error) {
	// old values become arguments of the deferred call, which Go
	// evaluates at the defer, on entry.
	var oldParams, oldArgs []string
	old := func(src, code string, pos token.Pos) (string, error) {
		t, err := r.oldType(src, pos, fn.Body.Lbrace)
		if err != nil {
			return "", err
		}
		missing := ""
		spelled := types.TypeString(t, r.qualifier(r.file, &missing))
		if missing != "" {
			return "", fmt.Errorf("%s: old(%s) has a type from %s, which this file does not import", r.fs.Position(pos), src, missing)
		}
		r.olds++
		name := fmt.Sprintf("schedtest_old%d", r.olds)
		oldParams = append(oldParams, name+" "+spelled)
		oldArgs = append(oldArgs, r.at(pos)+code)
		return name, nil
	}
	stmt, expr, err := r.check(cm, "ensures", name, fn.Body.Lbrace, old)
	if err != nil {
		return "", err
	}
	if err := r.unguarded(fn, cm); err != nil {
		return "", err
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
		typText := r.text(typ)
		if ell, ok := typ.(*ast.Ellipsis); ok {
			typText = "[]" + r.text(ell.Elt)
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
				params = append(params, id.Name+" *"+r.text(field.Type))
				args = append(args, "&"+id.Name)
				loads = append(loads, fmt.Sprintf("%[1]s := *%[1]s; _ = %[1]s;", id.Name))
			}
		}
	}
	params, args = append(params, oldParams...), append(args, oldArgs...)
	r.count++
	gen := fmt.Sprintf("schedtest_ensures%d", r.count)
	typeParams, typeArgs := "", ""
	if fn.Type.TypeParams != nil {
		typeParams = r.text(fn.Type.TypeParams)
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
		recv = "(" + recvName + " " + r.text(fn.Recv.List[0].Type) + ") "
		callee = recvName + "." + gen
	}
	fmt.Fprintf(&r.appended, "\nfunc %s%s%s(%s) {\n\tif schedtest_contractUnwinding() || !schedtest_contractBegin() { return }\n\t{ %s %s }\n}\n",
		recv, gen, typeParams, strings.Join(params, ", "), strings.Join(loads, " "), stmt)
	register := fmt.Sprintf("defer %s(%s);", callee, strings.Join(args, ", "))
	if len(oldArgs) > 0 {
		register = "if schedtest_contractBegin() { " + register + " schedtest_contractEnd(true) };"
	}
	return register, nil
}

// invariant adds a method that checks the invariant directives of a type.
func (r *fileContracts) invariant(gd *ast.GenDecl, ts *ast.TypeSpec) error {
	doc := ts.Doc
	if doc == nil && !gd.Lparen.IsValid() {
		doc = gd.Doc
	}
	if doc == nil {
		return nil
	}
	first, _ := utf8.DecodeRuneInString(ts.Name.Name)
	recv := string(unicode.ToLower(first))
	var body strings.Builder
	for _, cm := range doc.List {
		if contractKind(cm) != "invariant" {
			continue
		}
		r.attached[cm] = true
		if ts.TypeParams != nil {
			return fmt.Errorf("%s: invariants of generic types are not supported yet", r.fs.Position(cm.Slash))
		}
		r.recv = [2]string{recv, "(*" + ts.Name.Name + ")(nil)"}
		stmt, _, err := r.check(cm, "invariant", ts.Name.Name, ts.Pos(), nil)
		r.recv = [2]string{}
		if err != nil {
			return err
		}
		if strings.Contains(stmt, "schedtest_Held(") || strings.Contains(stmt, "schedtest_RHeld(") {
			return fmt.Errorf("%s: an invariant has no current actor to ask Held or RHeld about", r.fs.Position(cm.Slash))
		}
		body.WriteString(stmt)
	}
	if body.Len() > 0 {
		fmt.Fprintf(&r.appended, "\nfunc (%s *%s) %s() {\n\t%s\n}\n", recv, ts.Name.Name, invariantMethod, body.String())
	}
	return nil
}

// assert replaces an assert comment with its check.
func (r *fileContracts) assert(cm *ast.Comment) error {
	place, err := r.assertPlace(r.fs, r.tf, r.file, r.src, cm)
	if err != nil {
		return err
	}
	// old values in an assert are saved in locals, right after the
	// lock the function holds at the assert or else on entry.
	var lock ast.Stmt
	found := false
	old := func(src, code string, pos token.Pos) (string, error) {
		if !found {
			found = true
			if lock, err = r.heldLock(place, cm.Slash); err != nil {
				return "", err
			}
		}
		at0, scope := place.body.Lbrace+1, place.body.Lbrace
		if lock != nil {
			at0, scope = lock.End(), lock.End()
		}
		if _, err := r.oldType(src, pos, scope); err != nil {
			return "", err
		}
		r.olds++
		name := fmt.Sprintf("schedtest_old%d", r.olds)
		began := fmt.Sprintf("schedtest_began%d", r.olds)
		text := began + " := schedtest_contractBegin(); " + name + " := " + r.at(pos) + code + "; schedtest_contractEnd(" + began + ");" + r.at(at0)
		if lock != nil {
			text = ";" + text
		}
		r.inserts = append(r.inserts, insertion{r.tf.Offset(at0), 0, text})
		return name, nil
	}
	stmt, _, err := r.check(cm, "assert", contractName(place.fn), cm.Slash, old)
	if err != nil {
		return err
	}
	r.inserts = append(r.inserts, insertion{r.tf.Offset(cm.Slash), len(cm.Text), stmt})
	return nil
}

// oldFunc arranges for the value of x to be saved for one old(x) in a
// contract and returns the name that stands in for the call. src is x as
// written, code is x with its lock state calls replaced, and pos is where
// x starts in the file.
type oldFunc func(src, code string, pos token.Pos) (string, error)

// lockState returns the stub that stands in for a call of a lock state
// method and the pointer to pass it. The stub is empty unless the
// receiver is one of the sync types in lockStateStubs and the type has no
// real method of that name. call is part of expr, parsed on its own.
func (c *contracts) lockState(expr string, call *ast.CallExpr, scope token.Pos) (stub, arg string) {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || len(call.Args) != 0 {
		return "", ""
	}
	recv := expr[sel.X.Pos()-1 : sel.X.End()-1]
	tv, err := types.Eval(c.fs, c.pkg, scope, c.substitute(recv))
	if err != nil || tv.Type == nil {
		return "", ""
	}
	t, arg := tv.Type, "&("+recv+")"
	if ptr, ok := t.Underlying().(*types.Pointer); ok {
		t, arg = ptr.Elem(), recv
	}
	named, ok := types.Unalias(t).(*types.Named)
	if !ok || named.Obj().Pkg() == nil || named.Obj().Pkg().Path() != "sync" {
		return "", ""
	}
	if method, _, _ := types.LookupFieldOrMethod(tv.Type, true, c.pkg, sel.Sel.Name); method != nil {
		return "", ""
	}
	return lockStateStubs[[2]string{named.Obj().Name(), sel.Sel.Name}], arg
}

// plain returns expr in a form that type-checks in the package without
// its contracts. old(x) becomes (x), and a call of a lock state method
// becomes a call of a nil function with the same result type.
func (c *contracts) plain(expr string, scope token.Pos) string {
	parsed, err := parser.ParseExpr(expr)
	if err != nil {
		return expr
	}
	type edit struct {
		from, to int
		text     string
	}
	var edits []edit
	ast.Inspect(parsed, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		from, to := int(call.Pos())-1, int(call.End())-1
		if id, ok := call.Fun.(*ast.Ident); ok && id.Name == "old" {
			edits = append(edits, edit{from, from + len("old"), ""})
			return true
		}
		switch stub, _ := c.lockState(expr, call, scope); stub {
		case "":
			return true
		case "schedtest_Readers", "schedtest_Count", "schedtest_Waiters":
			edits = append(edits, edit{from, to, "(func() int)(nil)()"})
		default:
			edits = append(edits, edit{from, to, "(func() bool)(nil)()"})
		}
		return false
	})
	for _, e := range slices.Backward(edits) {
		expr = expr[:e.from] + e.text + expr[e.to:]
	}
	return expr
}

// code turns a contract expression into Go code. It replaces each old(x)
// with the name that old returns, and each call of a lock state method
// with its stub, see lockState. Other calls stay, so the type checker
// reports a method that does not exist. start is the position of expr in the file and scope a
// position inside the function the contract belongs to. old is nil where
// old has no meaning.
func (c *contracts) code(expr string, parsed ast.Expr, start, scope token.Pos, at func(token.Pos) string, old oldFunc) (string, error) {
	type edit struct {
		from, to int
		text     string
	}
	var edits []edit
	var err error
	ast.Inspect(parsed, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || err != nil {
			return err == nil
		}
		from, to := int(call.Pos())-1, int(call.End())-1
		if id, ok := call.Fun.(*ast.Ident); ok && id.Name == "old" {
			pos := start + token.Pos(from)
			switch {
			case old == nil:
				err = fmt.Errorf("%s: old has no meaning here", c.fs.Position(pos))
			case len(call.Args) != 1:
				err = fmt.Errorf("%s: old takes one value", c.fs.Position(pos))
			default:
				arg := call.Args[0]
				src := expr[arg.Pos()-1 : arg.End()-1]
				x, _ := parser.ParseExpr(src)
				var code, name string
				code, err = c.code(src, x, start+token.Pos(arg.Pos()-1), scope, at, nil)
				if err == nil {
					name, err = old(src, code, start+token.Pos(arg.Pos()-1))
				}
				edits = append(edits, edit{from, to, name + at(start+token.Pos(to))})
			}
			return false
		}
		stub, arg := c.lockState(expr, call, scope)
		if stub == "" {
			return true
		}
		edits = append(edits, edit{from, to, stub + "(" + arg + ")" + at(start+token.Pos(to))})
		return false
	})
	if err != nil {
		return "", err
	}
	for _, e := range slices.Backward(edits) {
		expr = expr[:e.from] + e.text + expr[e.to:]
	}
	return expr, nil
}

// oldType returns the type of x where it is saved, and rejects a type
// whose copy would share memory with the original, so a later write
// would change the old value too.
func (c *contracts) oldType(src string, pos, scope token.Pos) (types.Type, error) {
	tv, err := types.Eval(c.fs, c.pkg, scope, c.plain(src, scope))
	if err != nil {
		return nil, fmt.Errorf("%s: old: %v", c.fs.Position(pos), err)
	}
	t := types.Default(tv.Type)
	if !copiesWhole(t) {
		return nil, fmt.Errorf("%s: old(%s) would share memory with %s; save a number, bool, string or a struct or array of those, such as old(len(%s))", c.fs.Position(pos), src, t, src)
	}
	return t, nil
}

// copiesWhole reports whether assigning a value of type t copies all of
// it.
func copiesWhole(t types.Type) bool {
	switch u := t.Underlying().(type) {
	case *types.Basic:
		return u.Kind() != types.UnsafePointer && u.Kind() != types.UntypedNil
	case *types.Array:
		return copiesWhole(u.Elem())
	case *types.Struct:
		for f := range u.Fields() {
			if !copiesWhole(f.Type()) {
				return false
			}
		}
		return true
	}
	return false
}

// qualifier spells packages by the names file imports them as. A type
// from a package the file does not import cannot be spelled there, so
// the qualifier records the package in missing.
func (c *contracts) qualifier(file *ast.File, missing *string) types.Qualifier {
	names := map[string]string{}
	for _, spec := range file.Imports {
		path, _ := strconv.Unquote(spec.Path.Value)
		if spec.Name != nil {
			names[path] = spec.Name.Name
			continue
		}
		for _, imp := range c.pkg.Imports() {
			if imp.Path() == path {
				names[path] = imp.Name()
			}
		}
	}
	return func(p *types.Package) string {
		if p == c.pkg {
			return ""
		}
		name, ok := names[p.Path()]
		if !ok || name == "_" || name == "." {
			*missing = p.Path()
			return p.Name()
		}
		return name
	}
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

// place locates an assert: the declaration whose name failures report,
// the body of the innermost function around it, and the statements and
// clauses that enclose it inside that body, outermost first.
type place struct {
	fn     *ast.FuncDecl
	body   *ast.BlockStmt
	levels []level
}

// level is one node around an assert. list holds the statements of a
// block, or of the clause around the assert when the block is the body of
// a switch or select.
type level struct {
	node ast.Node
	list []ast.Stmt
}

// assertPlace checks that an assert comment stands where a statement
// can, and locates it. The comment must be alone on its line, between two
// statements of a block or case clause, and not after a statement that
// control never gets past, where it could never run.
func (c *contracts) assertPlace(fs *token.FileSet, tf *token.File, file *ast.File, src []byte, cm *ast.Comment) (place, error) {
	pos := cm.Slash
	var p place
	for _, decl := range file.Decls {
		if d, ok := decl.(*ast.FuncDecl); ok && d.Body != nil && d.Body.Lbrace < pos && pos < d.Body.Rbrace {
			p.fn, p.body = d, d.Body
		}
	}
	if p.fn == nil {
		return p, fmt.Errorf("%s: schedtest:assert belongs inside a function body", fs.Position(pos))
	}
	line := tf.LineStart(tf.PositionFor(pos, false).Line)
	if len(bytes.TrimSpace(src[tf.Offset(line):tf.Offset(pos)])) != 0 {
		return p, fmt.Errorf("%s: schedtest:assert must be on its own line", fs.Position(pos))
	}
	ast.Inspect(p.fn.Body, func(n ast.Node) bool {
		if n == nil || pos < n.Pos() || n.End() <= pos {
			return false
		}
		if lit, ok := n.(*ast.FuncLit); ok {
			p.body, p.levels = lit.Body, nil
			return true
		}
		block, ok := n.(*ast.BlockStmt)
		if !ok {
			p.levels = append(p.levels, level{node: n})
			return true
		}
		list := block.List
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
		p.levels = append(p.levels, level{block, list})
		return true
	})
	var list []ast.Stmt
	for _, l := range p.levels {
		if _, ok := l.node.(*ast.BlockStmt); ok {
			list = l.list
		}
	}
	if len(list) > 0 {
		switch list[0].(type) {
		case *ast.CaseClause, *ast.CommClause:
			// Before the first clause of a switch or select.
			return p, fmt.Errorf("%s: schedtest:assert must be a statement of its own", fs.Position(pos))
		}
	}
	for _, stmt := range list {
		if stmt.Pos() < pos && pos < stmt.End() {
			return p, fmt.Errorf("%s: schedtest:assert must be a statement of its own", fs.Position(pos))
		}
	}
	for _, l := range p.levels {
		list := l.list
		before := slices.IndexFunc(list, func(stmt ast.Stmt) bool { return stmt.End() > pos })
		if before < 0 {
			before = len(list)
		}
		switch stop := c.stop(list[:before]).(type) {
		case nil:
		case *ast.ReturnStmt:
			return p, fmt.Errorf("%s: schedtest:assert after return never runs", fs.Position(pos))
		case *ast.BranchStmt:
			return p, fmt.Errorf("%s: schedtest:assert after %s never runs", fs.Position(pos), stop.Tok)
		default:
			return p, fmt.Errorf("%s: schedtest:assert never runs, because control does not get past the statement at %s", fs.Position(pos), fs.Position(stop.Pos()))
		}
	}
	return p, nil
}

// stop returns the statement that keeps control from reaching the end of
// list, or nil. Only a label after it can let control back in.
func (c *contracts) stop(list []ast.Stmt) ast.Stmt {
	var stop ast.Stmt
	for _, stmt := range list {
		if _, ok := stmt.(*ast.LabeledStmt); ok {
			stop = nil
		}
		if stop == nil && c.stops(stmt, "") {
			stop = stmt
		}
	}
	return stop
}

// stops reports whether control never gets from stmt to the statement
// after it. These are the terminating statements of the Go specification
// and the branches. label is the label of stmt.
func (c *contracts) stops(stmt ast.Stmt, label string) bool {
	switch s := stmt.(type) {
	case *ast.ReturnStmt, *ast.BranchStmt:
		return true
	case *ast.ExprStmt:
		return c.panics(s)
	case *ast.BlockStmt:
		return c.stop(s.List) != nil && !breaks(s, label, false)
	case *ast.IfStmt:
		return s.Else != nil && c.stops(s.Body, label) && c.stops(s.Else, label)
	case *ast.ForStmt:
		return s.Cond == nil && !breaks(s.Body, label, true)
	case *ast.LabeledStmt:
		return c.stops(s.Stmt, s.Label.Name)
	case *ast.SwitchStmt:
		return c.clausesStop(s.Body, label, true)
	case *ast.TypeSwitchStmt:
		return c.clausesStop(s.Body, label, true)
	case *ast.SelectStmt:
		return c.clausesStop(s.Body, label, false)
	}
	return false
}

// clausesStop reports whether control leaves none of the clauses of a
// switch or select at its end. A switch without a default can also skip
// them all.
func (c *contracts) clausesStop(body *ast.BlockStmt, label string, needDefault bool) bool {
	for _, clause := range body.List {
		var list []ast.Stmt
		switch clause := clause.(type) {
		case *ast.CaseClause:
			list = clause.Body
			needDefault = needDefault && clause.List != nil
		case *ast.CommClause:
			list = clause.Body
		}
		if c.stop(list) == nil {
			return false
		}
	}
	return !needDefault && !breaks(body, label, true)
}

// breaks reports whether body holds a break to label, or one without a
// label that belongs to the statement around body when own is set.
func breaks(body ast.Node, label string, own bool) bool {
	found := false
	ast.Inspect(body, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncLit:
			return false
		case *ast.ForStmt, *ast.RangeStmt, *ast.SwitchStmt, *ast.TypeSwitchStmt, *ast.SelectStmt:
			// An unlabeled break inside belongs to n.
			found = found || label != "" && breaksTo(n, label)
			return false
		case *ast.BranchStmt:
			if n.Tok == token.BREAK {
				found = found || n.Label == nil && own || n.Label != nil && n.Label.Name == label
			}
		}
		return true
	})
	return found
}

// breaksTo reports whether n holds a break to label.
func breaksTo(n ast.Node, label string) bool {
	found := false
	ast.Inspect(n, func(n ast.Node) bool {
		b, ok := n.(*ast.BranchStmt)
		found = found || ok && b.Tok == token.BREAK && b.Label != nil && b.Label.Name == label
		_, lit := n.(*ast.FuncLit)
		return !lit
	})
	return found
}

// panics reports whether stmt calls the predeclared panic.
func (c *contracts) panics(stmt *ast.ExprStmt) bool {
	call, ok := stmt.X.(*ast.CallExpr)
	if !ok {
		return false
	}
	id, ok := call.Fun.(*ast.Ident)
	return ok && id.Name == "panic" && c.info.Types[id].IsBuiltin()
}

// heldLock returns the statement that took the lock the function holds
// at pos, or nil when it holds none. It is the nearest Lock or RLock of a
// sync mutex among the statements before pos in the enclosing blocks,
// unless a later Unlock or RUnlock of the same mutex released it. A Wait
// on a sync.Cond, or a loop that only waits, counts as taking the lock,
// since Wait releases it and takes it again. A deferred unlock releases
// nothing before the function returns.
//
// When another path to pos changes the locks, through a nested block or
// the next iteration of a loop, the held lock depends on the path, and
// heldLock reports an error.
func (c *contracts) heldLock(p place, pos token.Pos) (ast.Stmt, error) {
	depends := func(at, within ast.Node) (ast.Stmt, error) {
		return nil, fmt.Errorf("%s: old depends on which path reached it, because %s locks or unlocks inside %s", c.fs.Position(pos), c.fs.Position(at.Pos()), c.fs.Position(within.Pos()))
	}
	s := lockScan{contracts: c, released: map[string]bool{}}
	jumps := false
	ast.Inspect(p.body, func(n ast.Node) bool {
		b, ok := n.(*ast.BranchStmt)
		jumps = jumps || ok && b.Tok == token.GOTO
		return !jumps
	})
	if jumps {
		if at := s.scan(p.body, func([]ast.Stmt) bool { return false }); at != nil {
			return depends(at, p.body)
		}
	}
	for _, l := range slices.Backward(p.levels) {
		for _, stmt := range slices.Backward(l.list) {
			if stmt.End() > pos {
				continue
			}
			switch stmt.(type) {
			case *ast.CaseClause, *ast.CommClause:
				// An earlier clause is another path.
				continue
			}
			switch mutex, method := c.lockCall(stmt); method {
			case "Lock", "RLock":
				if s.released[mutex] {
					continue
				}
				if s.waited != nil {
					return depends(s.waited, p.body)
				}
				return stmt, nil
			case "Unlock", "RUnlock":
				s.released[mutex] = true
				continue
			}
			if c.waits(stmt) && len(s.released) == 0 {
				return stmt, nil
			}
			if at := s.find(stmt, false); at != nil {
				return depends(at, stmt)
			}
		}
		// Control came through the head of the statement around the block,
		// and in a loop maybe through all of it.
		var heads []ast.Node
		switch n := l.node.(type) {
		case *ast.ForStmt, *ast.RangeStmt:
			if at := s.find(n, true); at != nil {
				return depends(at, n)
			}
		case *ast.IfStmt:
			heads = []ast.Node{n.Init, n.Cond}
		case *ast.SwitchStmt:
			heads = []ast.Node{n.Init, n.Tag}
			for _, clause := range n.Body.List {
				for _, x := range clause.(*ast.CaseClause).List {
					heads = append(heads, x)
				}
			}
		case *ast.TypeSwitchStmt:
			heads = []ast.Node{n.Init, n.Assign}
		}
		for _, head := range heads {
			if at := s.find(head, false); at != nil {
				return depends(at, l.node)
			}
		}
	}
	return nil, nil
}

// lockScan looks for calls that change which locks a function holds.
type lockScan struct {
	*contracts
	// released holds the mutexes that every path to the assert unlocks
	// after the code still to scan, so what that code does to them has no
	// effect.
	released map[string]bool
	// waited is a Wait that may have retaken one of the released mutexes
	// or another one.
	waited ast.Node
}

// find returns a call in n that locks or unlocks a mutex on a path that
// goes on past the end of n, or nil. When n is a loop around the assert,
// loop is set, and a path to its next iteration counts too.
func (s *lockScan) find(n ast.Node, loop bool) ast.Node {
	if n == nil {
		return nil
	}
	return s.scan(n, s.leaving(n, loop))
}

// scan returns a call in n that locks or unlocks a mutex, or nil. It skips
// the statement lists that leaves reports.
func (s *lockScan) scan(n ast.Node, leaves func([]ast.Stmt) bool) ast.Node {
	var found ast.Node
	ast.Inspect(n, func(n ast.Node) bool {
		if found != nil {
			return false
		}
		switch n := n.(type) {
		case *ast.FuncLit, *ast.DeferStmt, *ast.GoStmt:
			return false
		case *ast.BlockStmt:
			return !leaves(n.List)
		case *ast.CaseClause:
			return !leaves(n.Body)
		case *ast.CommClause:
			return !leaves(n.Body)
		case *ast.CallExpr:
			if lit, ok := ast.Unparen(n.Fun).(*ast.FuncLit); ok {
				// A return in it does not leave the function around it.
				found = s.scan(lit.Body, func([]ast.Stmt) bool { return false })
			}
		case *ast.SelectorExpr:
			mutex, method, _ := s.lockMethod(n)
			switch {
			case method == "Wait" && len(s.released) > 0:
				s.waited = n
			case method != "" && !s.released[mutex]:
				found = n
			}
		}
		return found == nil
	})
	return found
}

// leaving returns a function that reports whether control leaves n from a
// statement list inside it: the list ends in a return, a panic or a branch
// out of n, and no other branch in it stays in n. With loop set, n is a
// loop, and a branch to its next iteration stays.
func (s *lockScan) leaving(n ast.Node, loop bool) func([]ast.Stmt) bool {
	stays := map[*ast.BranchStmt]bool{}
	var around []ast.Node
	ast.Inspect(n, func(n ast.Node) bool {
		if n == nil {
			around = around[:len(around)-1]
			return true
		}
		if _, ok := n.(*ast.FuncLit); ok {
			return false
		}
		if b, ok := n.(*ast.BranchStmt); ok {
			stays[b] = b.Tok == token.GOTO || b.Tok == token.FALLTHROUGH || b.Tok == token.CONTINUE && b.Label != nil && loop
			for i, outer := range around {
				switch outer := outer.(type) {
				case *ast.LabeledStmt:
					stays[b] = stays[b] || b.Label != nil && b.Label.Name == outer.Label.Name
				case *ast.ForStmt, *ast.RangeStmt:
					stays[b] = stays[b] || b.Label == nil && (b.Tok == token.CONTINUE || i > 0 || !loop)
				case *ast.SwitchStmt, *ast.TypeSwitchStmt, *ast.SelectStmt:
					stays[b] = stays[b] || b.Label == nil && b.Tok == token.BREAK
				}
			}
		}
		around = append(around, n)
		return true
	})
	return func(list []ast.Stmt) bool {
		if len(list) == 0 {
			return false
		}
		switch last := list[len(list)-1].(type) {
		case *ast.ReturnStmt, *ast.BranchStmt:
		case *ast.ExprStmt:
			if !s.panics(last) {
				return false
			}
		default:
			return false
		}
		for _, stmt := range list {
			back := false
			ast.Inspect(stmt, func(n ast.Node) bool {
				b, ok := n.(*ast.BranchStmt)
				back = back || ok && stays[b]
				return !back
			})
			if back {
				return false
			}
		}
		return true
	}
}

// waits reports whether stmt is only a Wait on a sync.Cond, or a loop with
// nothing else in its body.
func (c *contracts) waits(stmt ast.Stmt) bool {
	if loop, ok := stmt.(*ast.ForStmt); ok && loop.Init == nil && loop.Post == nil && len(loop.Body.List) == 1 {
		stmt = loop.Body.List[0]
	}
	_, method := c.lockCall(stmt)
	return method == "Wait"
}

// lockCall returns the mutex and method of a statement that is only a
// call of a sync lock method, see lockMethod.
func (c *contracts) lockCall(stmt ast.Stmt) (mutex, method string) {
	expr, ok := stmt.(*ast.ExprStmt)
	if !ok {
		return "", ""
	}
	call, ok := expr.X.(*ast.CallExpr)
	if !ok {
		return "", ""
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return "", ""
	}
	mutex, method, known := c.lockMethod(sel)
	if !known {
		return "", ""
	}
	return mutex, method
}

// lockMethod returns the name of the method that sel selects when it
// locks or unlocks a mutex or waits on a sync.Cond, and otherwise an
// empty string. mutex spells the receiver, with the embedded fields that
// the selector leaves out. known is false for a method that has only the
// name in common with those of package sync.
func (c *contracts) lockMethod(sel *ast.SelectorExpr) (mutex, method string, known bool) {
	name := sel.Sel.Name
	switch name {
	case "Lock", "RLock", "Unlock", "RUnlock", "TryLock", "TryRLock", "Wait":
	default:
		return "", "", false
	}
	mutex = types.ExprString(sel.X)
	s := c.info.Selections[sel]
	if s != nil {
		t := s.Recv()
		for _, i := range s.Index()[:len(s.Index())-1] {
			if ptr, ok := t.Underlying().(*types.Pointer); ok {
				t = ptr.Elem()
			}
			f := t.Underlying().(*types.Struct).Field(i)
			mutex, t = mutex+"."+f.Name(), f.Type()
		}
		if ptr, ok := types.Unalias(t).(*types.Pointer); ok {
			t = ptr.Elem()
		}
		switch special(t) {
		case "sync.Mutex", "sync.RWMutex", "sync.Locker", "sync.Cond":
			return mutex, name, true
		}
	}
	if name == "Wait" {
		return "", "", false
	}
	return mutex, name, false
}

// substitute replaces the identifier c.recv[0] in a receiver expression
// with c.recv[1].
func (c *contracts) substitute(recv string) string {
	if c.recv[0] == "" {
		return recv
	}
	x, err := parser.ParseExpr(recv)
	if err != nil {
		return recv
	}
	// A selector's field name is not the receiver.
	fields := map[*ast.Ident]bool{}
	var spots []int
	ast.Inspect(x, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.SelectorExpr:
			fields[n.Sel] = true
		case *ast.Ident:
			if n.Name == c.recv[0] && !fields[n] {
				spots = append(spots, int(n.Pos())-1)
			}
		}
		return true
	})
	for _, at := range slices.Backward(spots) {
		recv = recv[:at] + c.recv[1] + recv[at+len(c.recv[0]):]
	}
	return recv
}

// typeCheck is one value whose type has invariants. The value lives in
// memory that setup allocated, so its address never moves.
type typeCheck struct {
	addr    int64
	fn      int64   // function ID of the type's invariant method
	mutexes []int64 // addresses of the mutexes inside the value
}

// typeInvariants finds the invariant methods that the contract rewrite
// added to the types of local packages. A type that embeds one of them has
// the method too, but the invariant is about the embedded value, whose
// mutexes say when it is at rest.
func typeInvariants(prog *ssa.Program) map[types.Type]*ssa.Function {
	found := map[types.Type]*ssa.Function{}
	for _, pkg := range prog.AllPackages() {
		for _, member := range pkg.Members {
			t, ok := member.(*ssa.Type)
			if !ok {
				continue
			}
			// Method sets are slow to build, so look for the declared
			// method first. That also leaves out promoted ones.
			named, ok := types.Unalias(t.Type()).(*types.Named)
			if !ok {
				continue
			}
			for m := range named.Methods() {
				if m.Name() == invariantMethod {
					sel := types.NewMethodSet(types.NewPointer(named)).Lookup(m.Pkg(), invariantMethod)
					found[named] = prog.MethodValue(sel)
				}
			}
		}
	}
	return found
}

// findTypeChecks lists the values with invariants in the memory that setup
// allocated, including values nested in the fields and elements of other
// values. Values that actors allocate later are not checked.
func (s *image) findTypeChecks(invariants map[types.Type]*ssa.Function) []typeCheck {
	if len(invariants) == 0 {
		return nil
	}
	var checks []typeCheck
	var walk func(addr int64, t types.Type)
	walk = func(addr int64, t types.Type) {
		if fn := invariants[types.Unalias(t)]; fn != nil {
			c := typeCheck{addr: addr, fn: s.function(fn).id}
			mutexes(addr, t, &c.mutexes)
			checks = append(checks, c)
		}
		switch u := t.Underlying().(type) {
		case *types.Struct:
			for i := range u.NumFields() {
				walk(addr+offset(u, i), u.Field(i).Type())
			}
		case *types.Array:
			for i := range u.Len() {
				walk(addr+i*width(u.Elem()), u.Elem())
			}
		}
	}
	for _, obj := range s.objects[:s.fixed] {
		if obj.elem == nil {
			continue
		}
		size := width(obj.elem)
		for addr := obj.base; addr+size <= obj.base+obj.size; addr += size {
			walk(addr, obj.elem)
		}
	}
	return checks
}

// mutexes appends the addresses of the sync.Mutex and sync.RWMutex
// values stored inside a value of type t at addr.
func mutexes(addr int64, t types.Type, out *[]int64) {
	switch special(t) {
	case "sync.Mutex", "sync.RWMutex":
		*out = append(*out, addr)
		return
	}
	switch u := t.Underlying().(type) {
	case *types.Struct:
		for i := range u.NumFields() {
			mutexes(addr+offset(u, i), u.Field(i).Type(), out)
		}
	case *types.Array:
		for i := range u.Len() {
			mutexes(addr+i*width(u.Elem()), u.Elem(), out)
		}
	}
}

// atRest reports whether no actor holds a mutex inside the value, so its
// invariants must hold. A step that locks one of them changes the answer,
// so the reads count as accesses of the current step.
func (s *image) atRest(c typeCheck) bool {
	for _, mu := range c.mutexes {
		switch {
		case s.tracking == nil:
		case s.exactWords != nil:
			s.exactWords.reads = append(s.exactWords.reads, mu)
		default:
			s.tracking.Read |= resourceBit(mu)
		}
		if s.load(mu) != 0 {
			return false
		}
	}
	return true
}

// unguarded rejects an ensures of a function that releases a lock when
// the condition reads a field that a lock guards. The check runs after
// the release, so another actor may be in the middle of changing the
// field. A function that never unlocks, such as a helper whose caller
// holds the lock, keeps it held across the check.
func (c *contracts) unguarded(fn *ast.FuncDecl, cm *ast.Comment) error {
	var unlock ast.Node
	called := map[ast.Expr]bool{} // literals that the function itself calls
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.GoStmt:
			if _, ok := ast.Unparen(n.Call.Fun).(*ast.FuncLit); ok {
				return false
			}
		case *ast.CallExpr:
			called[ast.Unparen(n.Fun)] = true
		case *ast.FuncLit:
			return called[n]
		case *ast.SelectorExpr:
			if unlock == nil && (n.Sel.Name == "Unlock" || n.Sel.Name == "RUnlock") {
				unlock = n
			}
		}
		return true
	})
	if unlock == nil {
		return nil
	}
	if c.guarded == nil {
		c.guarded = c.guardedFields()
	}
	// Type the condition again on its own to learn which fields it reads.
	_, text, _ := gosource.Directive(cm.Text)
	expr, err := parser.ParseExpr(c.plain(text, fn.Body.Lbrace))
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
	part := map[ast.Expr]bool{} // selectors that only lead to a longer one
	ast.Inspect(expr, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if !ok || part[sel] {
			return true
		}
		path := guardedPath(info, sel)
		if path == nil {
			return true
		}
		for x := sel.X; ; {
			switch e := x.(type) {
			case *ast.ParenExpr:
				x = e.X
				continue
			case *ast.IndexExpr:
				x = e.X
				continue
			case *ast.SelectorExpr:
				part[e] = true
				x = e.X
				continue
			}
			break
		}
		for _, written := range c.guarded {
			// Either one can contain the other.
			if n := min(len(path), len(written)); read == nil && slices.Equal(path[:n], written[:n]) {
				read = sel
			}
		}
		return true
	})
	if read != nil {
		return fmt.Errorf("%s: ensures reads %s after %s releases the lock that guards it, at %s; check it with an assert inside the critical section or an invariant", c.fs.Position(cm.Slash), types.ExprString(read), fn.Name.Name, c.fs.Position(unlock.Pos()))
	}
	return nil
}

// guardedFields finds the fields that a lock guards: fields that some
// assignment in the package writes and whose struct also holds a
// sync.Mutex or sync.RWMutex, see guardedPath. A field set only by
// composite literals does not change after construction and needs no
// guard.
func (c *contracts) guardedFields() [][]*types.Var {
	guarded := [][]*types.Var{}
	mark := func(x ast.Expr) {
		if path := guardedPath(c.info, x); path != nil {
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
			}
			return true
		})
	}
	return guarded
}

// guardedPath returns the fields that lead from a struct with a mutex to
// the memory x names, outermost first. In c.stats.n, where only c holds a
// mutex, they are stats and n. It returns nil when no enclosing struct
// value holds a mutex, since a pointer on the way leads to memory that
// another lock may guard.
func guardedPath(info *types.Info, x ast.Expr) []*types.Var {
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
			for _, i := range s.Index() {
				if ptr, ok := t.Underlying().(*types.Pointer); ok {
					t = ptr.Elem()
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
			if _, ok := s.Recv().Underlying().(*types.Pointer); ok {
				return nil
			}
			path = append(fields, path...)
			x = e.X
		default:
			return nil
		}
	}
}

// holdsMutex reports whether a field of st is a sync.Mutex or
// sync.RWMutex.
func holdsMutex(st *types.Struct) bool {
	for f := range st.Fields() {
		switch special(f.Type()) {
		case "sync.Mutex", "sync.RWMutex":
			return true
		}
	}
	return false
}

// lockOrder parses a lock order directive into calls of the stubs that
// carry it to analysis. "A.f < B.g < C.h" says an actor takes A.f before
// B.g and B.g before C.h. "A.f by k" says it takes two A.f locks in
// increasing order of the integer field k of their values.
func (c *contracts) lockOrder(cm *ast.Comment) (string, error) {
	_, text, _ := gosource.Directive(cm.Text)
	text, _, _ = strings.Cut(text, "//")
	pos := c.fs.Position(cm.Slash)
	site := strconv.Quote(fmt.Sprintf("%s:%d", filepath.Base(pos.Filename), pos.Line))
	fail := func(format string, args ...any) (string, error) {
		return "", fmt.Errorf("%s: schedtest:lockorder: %s", pos, fmt.Sprintf(format, args...))
	}
	// class resolves Type.field to the qualified type and its struct.
	class := func(name string) (string, string, *types.Struct, error) {
		name = strings.TrimSpace(name)
		typ, field, ok := strings.Cut(name, ".")
		obj, _ := c.pkg.Scope().Lookup(typ).(*types.TypeName)
		if !ok || obj == nil {
			return "", "", nil, fmt.Errorf("%s: schedtest:lockorder: %q is not Type.field of a type in this package", pos, name)
		}
		// Locks have the class of the defined type. An alias has no class
		// of its own, see lockClassOf.
		named, ok := types.Unalias(obj.Type()).(*types.Named)
		if !ok {
			return "", "", nil, fmt.Errorf("%s: schedtest:lockorder: %s is an alias of a type without a name", pos, typ)
		}
		if named.TypeArgs().Len() > 0 {
			return "", "", nil, fmt.Errorf("%s: schedtest:lockorder: %s is one instance of the generic type %s; the order covers every instance, so name that type in its own package", pos, typ, named.Obj().Name())
		}
		if st, ok := named.Underlying().(*types.Struct); ok {
			for f := range st.Fields() {
				if f.Name() == field && (special(f.Type()) == "sync.Mutex" || special(f.Type()) == "sync.RWMutex") {
					return strconv.Quote(className(named)), strconv.Quote(field), st, nil
				}
			}
		}
		return "", "", nil, fmt.Errorf("%s: schedtest:lockorder: %s has no sync.Mutex or sync.RWMutex field %s", pos, typ, field)
	}
	if words := strings.Fields(text); len(words) == 3 && words[1] == "by" {
		lock, key := words[0], words[2]
		typ, field, st, err := class(lock)
		if err != nil {
			return "", err
		}
		for f := range st.Fields() {
			if b, ok := f.Type().Underlying().(*types.Basic); ok && f.Name() == key && b.Info()&types.IsInteger != 0 {
				return fmt.Sprintf("\tschedtest_lockBy(%s, %s, %q, %s)\n", typ, field, key, site), nil
			}
		}
		typ, _, _ = strings.Cut(lock, ".")
		return fail("%s has no integer field %s", typ, key)
	}
	names := strings.Split(text, "<")
	if len(names) < 2 {
		return fail("write A.f < B.g or A.f by key")
	}
	var calls strings.Builder
	for i := range len(names) - 1 {
		at, af, _, err := class(names[i])
		if err != nil {
			return "", err
		}
		bt, bf, _, err := class(names[i+1])
		if err != nil {
			return "", err
		}
		fmt.Fprintf(&calls, "\tschedtest_lockBefore(%s, %s, %s, %s, %s)\n", at, af, bt, bf, site)
	}
	return calls.String(), nil
}
