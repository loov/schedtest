// Package contract turns contract directives in Go source, such as
// //schedtest:requires, into Go code that the model runs. It only
// rewrites source. See docs/contracts.md for the directives.
package contract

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
)

// kind returns the kind of contract a comment holds, or an empty string.
// requires and ensures stand in the doc comment of a function, invariant in
// that of a type, assert and snapshot on a line of their own inside a function
// body, and lockorder anywhere at package level. See docs/contracts.md.
func kind(cm *ast.Comment) string {
	if name, _, _ := gosource.Directive(cm.Text); gosource.IsContract(name) {
		return name
	}
	return ""
}

// InvariantPrefix marks generated functions that check type invariants.
const InvariantPrefix = "schedtest_invariant_"

// stubs declares the calls that contract code makes. The model runs
// them as intrinsics, except for schedtest_lockBefore and schedtest_lockBy,
// which its analysis reads. schedtest_contract fails the run with the message
// when the condition is false, naming the caller when the first flag is true.
// The second flag says that the condition uses old values or snapshots.
//
// A contract runs between schedtest_contractBegin and either
// schedtest_contract or schedtest_contractEnd. In between it cannot change
// the program. schedtest_contractBegin returns false inside another
// contract, which leaves the inner one out. Its argument says that the
// contract keeps the values it reads, as old does.
//
// schedtest_snapshotBegin and schedtest_snapshotEnd do the same around the
// variable that a snapshot declares. Inside another contract the first one
// continues at the second with the same number. A branch in Go could do that
// as well, but then the variable would hold one of two values.
//
// The stubs from schedtest_Held to schedtest_Waiters read lock state for
// the methods that contracts can call on sync values, see lockStateStubs.
const stubs = `func schedtest_contract(bool, string, bool, bool) {}
func schedtest_contractUnwinding() bool { return 0 != 0 }
func schedtest_contractBegin(bool) bool { return 0 == 0 }
func schedtest_contractEnd() {}
func schedtest_snapshotBegin(int) {}
func schedtest_snapshotEnd(int) {}
func schedtest_Held[T interface{}](*T) bool { return 0 != 0 }
func schedtest_RHeld[T interface{}](*T) bool { return 0 != 0 }
func schedtest_MutexLocked[T interface{}](*T) bool { return 0 != 0 }
func schedtest_RWMutexLocked[T interface{}](*T) bool { return 0 != 0 }
func schedtest_Readers[T interface{}](*T) int { return 0 }
func schedtest_Count[T interface{}](*T) int { return 0 }
func schedtest_Done[T interface{}](*T) bool { return 0 != 0 }
func schedtest_Waiters[T interface{}](*T) int { return 0 }
func schedtest_lockBefore(string, string, string, string, string) {}
func schedtest_lockBy(string, string, string, string) {}
`

// Operations maps each stub that the model runs to the name of its
// operation.
var Operations = map[string]string{
	"schedtest_contract":          "check",
	"schedtest_contractUnwinding": "unwinding",
	"schedtest_contractBegin":     "begin",
	"schedtest_contractEnd":       "end",
	"schedtest_snapshotBegin":     "snapshotBegin",
	"schedtest_snapshotEnd":       "snapshotEnd",
	"schedtest_Held":              "Held",
	"schedtest_RHeld":             "RHeld",
	"schedtest_MutexLocked":       "MutexLocked",
	"schedtest_RWMutexLocked":     "RWMutexLocked",
	"schedtest_Readers":           "Readers",
	"schedtest_Count":             "Count",
	"schedtest_Done":              "Done",
	"schedtest_Waiters":           "Waiters",
}

// lockStateStubs maps a sync type and a method that contracts may call on
// it to the stub that the model runs in its place.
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

// Present reports whether a file parsed with its comments carries a
// contract.
func Present(file *ast.File) bool {
	return slices.ContainsFunc(file.Comments, func(group *ast.CommentGroup) bool {
		return slices.ContainsFunc(group.List, func(cm *ast.Comment) bool { return kind(cm) != "" })
	})
}

// Rewriter rewrites the contract directives of one package into Go code
// before type checking. The rewrite keeps the line and column of every
// original token, and line directives place contract code at its comment.
type Rewriter struct {
	fs       *token.FileSet
	pkg      *types.Package              // the package checked without its contracts
	info     *types.Info                 // types, uses and selections from that check
	files    []*ast.File                 // the files of that check
	decls    map[token.Pos]*ast.FuncDecl // local functions and methods
	values   map[token.Pos][]binding     // assignments and callback arguments throughout the package
	elements map[token.Pos][]element     // assignments to elements of those variables
	// A method expression gets its receiver from each call site.
	unlockReceivers map[*ast.SelectorExpr][]binding
	// A pointer to the variable can replace its slice header.
	addressed map[token.Pos]bool
	// guarded holds the fields that a lock guards, see guardedFields.
	guarded *guardedWrites
	tracing
	views  fieldViews // fields sharing storage through conversions
	count  int        // generated functions so far, for unique names
	olds   int        // values of old in ensures so far, for unique names
	scopes int        // expressions checked so far, for unique positions
	// arguments maps type parameters to the types supplied at instantiation.
	arguments map[*types.TypeParam][]types.Type
	// open holds the parameters of functions that other packages can call,
	// see fromOutside.
	open map[token.Pos]bool
	held map[types.Type]bool // results of heldType
	// installs holds the arguments of calls such as log.SetOutput by
	// package, see installed.
	installs map[string][]binding
	// snapshots holds the variables that snapshots declare, see snapshot.
	snapshots map[types.Object]bool
	stubbed   map[string]bool // stubs already added to a file
	// checked holds the declaration, of the type or an alias, that has the
	// invariants of each type.
	checked map[*types.TypeName]*ast.TypeSpec
}

// New returns a Rewriter for a package that was checked without its
// contracts. files holds the files of that check and info its types, uses,
// scopes and selections.
func New(fs *token.FileSet, pkg *types.Package, info *types.Info, files []*ast.File) *Rewriter {
	return &Rewriter{fs: fs, pkg: pkg, info: info, files: slices.Clone(files), snapshots: map[types.Object]bool{}, stubbed: map[string]bool{}, checked: map[*types.TypeName]*ast.TypeSpec{}}
}

// insertion replaces cut bytes at offset with text.
type insertion struct {
	offset, cut int
	text        string
}

// splice applies edits that do not overlap to src. Those at one offset keep
// their order.
func splice(src []byte, edits []insertion) []byte {
	slices.SortStableFunc(edits, func(a, b insertion) int { return a.offset - b.offset })
	n := len(src)
	for _, e := range edits {
		n += len(e.text) - e.cut
	}
	out := make([]byte, 0, n)
	at := 0
	for _, e := range edits {
		out = append(out, src[at:e.offset]...)
		out = append(out, e.text...)
		at = e.offset + e.cut
	}
	return append(out, src[at:]...)
}

// fileContracts rewrites the contracts of one file.
type fileContracts struct {
	*Rewriter
	tf   *token.File
	file *ast.File
	src  []byte
	live map[*[]ast.Stmt][]bool // reachable statement boundaries, see buildFlow
	// attached marks the comments whose place in a doc comment is right.
	attached map[*ast.Comment]bool
	needed   map[string]bool // stubs called by generated code
	inserts  []insertion
	appended strings.Builder // declarations for the end of the file
}

// Rewrite returns src with its contracts as Go code. file must be one of the
// files given to New, parsed from src with its comments, since the types of
// that check belong to its nodes.
func (c *Rewriter) Rewrite(file *ast.File, src []byte) ([]byte, error) {
	r := &fileContracts{Rewriter: c, tf: c.fs.File(file.Pos()), file: file, src: src, attached: map[*ast.Comment]bool{}, needed: map[string]bool{}}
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
			switch kind := kind(cm); kind {
			case "lockorder":
				inFunc := false
				ast.Inspect(file, func(n ast.Node) bool {
					if n == nil || n.Pos() > cm.Slash || cm.Slash >= n.End() {
						return false
					}
					switch n.(type) {
					case *ast.FuncDecl, *ast.FuncLit:
						inFunc = true
					}
					return !inFunc
				})
				if inFunc {
					return nil, fmt.Errorf("%s: schedtest:lockorder belongs at package level", c.fs.Position(cm.Slash))
				}
				calls, err := r.lockOrder(cm)
				if err != nil {
					return nil, err
				}
				orders.WriteString(calls)
			case "invariant":
				if local(file, cm) {
					return nil, fmt.Errorf("%s: invariants of types declared inside a function are not supported", c.fs.Position(cm.Slash))
				}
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
			case "snapshot":
				if err := r.snapshot(cm); err != nil {
					return nil, err
				}
			}
		}
	}
	if orders.Len() > 0 {
		// Nothing calls this function. Analysis reads the declared order
		// from the constant arguments of its calls.
		c.count++
		fmt.Fprintf(&r.appended, "\nfunc %s%d() {\n%s}\n", LockOrderPrefix, c.count, orders.String())
	}
	for stub := range strings.Lines(stubs) {
		words := strings.FieldsFunc(stub, func(r rune) bool { return r != '_' && !unicode.IsLetter(r) && !unicode.IsDigit(r) })
		name := words[1] // after func
		if !c.stubbed[name] && r.needed[name] {
			// Go lets a package declare these names anew.
			for _, typ := range []string{"bool", "int", "string"} {
				if _, obj := c.info.Scopes[file].LookupParent(typ, token.NoPos); obj != types.Universe.Lookup(typ) && slices.Contains(words, typ) {
					return nil, fmt.Errorf("%s: contracts need the predeclared %s", c.fs.Position(obj.Pos()), typ)
				}
			}
			c.stubbed[name] = true
			r.appended.WriteByte('\n')
			r.appended.WriteString(stub)
		}
	}
	r.inserts = append(r.inserts, insertion{len(src), 0, r.appended.String()})
	return splice(src, r.inserts), nil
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

// parse types the expression that ends the comment cm. It leaves out a
// comment after the expression, which would hide the code that the rewrite
// adds.
func (r *fileContracts) parse(cm *ast.Comment, kind, expr string, in scope) (*typed, error) {
	start := cm.Slash + token.Pos(len(strings.TrimSpace(cm.Text))-len(expr))
	parsed, err := parser.ParseExpr(expr)
	if list, ok := errors.AsType[scanner.ErrorList](err); ok && len(list) > 0 {
		return nil, fmt.Errorf("%s: %s: %s", r.fs.Position(start+token.Pos(list[0].Pos.Column-1)), kind, list[0].Msg)
	} else if err != nil {
		return nil, fmt.Errorf("%s: %s: %v", r.fs.Position(start), kind, err)
	}
	return r.typed(parsed, expr[:parsed.End()-1], start, in)
}

// available checks that a reference inserted in the program, or at pos
// inside the contract expression, will bind to the generated declaration.
func (r *fileContracts) available(t *typed, name string, pos token.Pos) error {
	if _, obj := t.in.LookupParent(name, t.in.pos); obj != nil {
		return fmt.Errorf("%s: declaration hides %s needed by a contract at %s", r.fs.Position(obj.Pos()), name, r.fs.Position(t.start))
	}
	if pos.IsValid() {
		for _, scope := range t.info.Scopes {
			if scope.Contains(pos) && scope.Lookup(name) != nil {
				return fmt.Errorf("%s: local declaration hides %s needed by the contract", r.fs.Position(t.start+pos-1), name)
			}
		}
	}
	return nil
}

// stubs records calls made by the rewrite outside the contract expression.
func (r *fileContracts) stubs(t *typed, names ...string) error {
	for _, name := range names {
		if err := r.available(t, name, token.NoPos); err != nil {
			return err
		}
		r.needed[name] = true
	}
	return nil
}

// check turns the contract t in cm into a statement that fails the run when
// it does not hold. name is the function or type that failures report.
func (r *fileContracts) check(cm *ast.Comment, kind, name string, t *typed, old oldFunc) (string, error) {
	pos := r.fs.Position(cm.Slash)
	msg := fmt.Sprintf("%s:%d: %s %s %s", filepath.Base(pos.Filename), pos.Line, name, kind, t.src)
	usesOld := len(t.olds) > 0 || r.usesSnapshot(t)
	if typ := t.info.TypeOf(t.checked); !types.AssignableTo(typ, types.Typ[types.Bool]) {
		return "", fmt.Errorf("%s: %s is not a bool", r.fs.Position(t.start), t.src)
	}
	code, err := r.code(t, old)
	if err != nil {
		return "", err
	}
	if kind != "invariant" {
		msg = kind + " failed at " + msg
	}
	if err := r.stubs(t, "schedtest_contract"); err != nil {
		return "", err
	}
	stmt := fmt.Sprintf("%sschedtest_contract(%s%s, %s, %s, %s);", r.at(cm.Slash), r.at(t.start), code, strconv.Quote(msg), gosource.Bool(kind == "requires"), gosource.Bool(usesOld))
	if kind == "requires" || kind == "assert" {
		if err := r.stubs(t, "schedtest_contractBegin"); err != nil {
			return "", err
		}
		stmt = fmt.Sprintf("%sif schedtest_contractBegin(%s) { %s };", r.at(cm.Slash), gosource.Bool(false), stmt)
	}
	return stmt, nil
}

func (r *fileContracts) usesSnapshot(t *typed) bool {
	for obj := range t.uses {
		if r.snapshots[obj] {
			return true
		}
	}
	return false
}

// function rewrites the requires and ensures directives of fn into code
// at the start of its body.
func (r *fileContracts) function(fn *ast.FuncDecl) error {
	var requires, ensures []*ast.Comment
	for _, cm := range fn.Doc.List {
		switch kind(cm) {
		case "requires":
			requires = append(requires, cm)
		case "ensures":
			ensures = append(ensures, cm)
		case "assert", "snapshot":
			return fmt.Errorf("%s: schedtest:%s belongs inside a function body", r.fs.Position(cm.Slash), kind(cm))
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
	// A failed requires blames the caller before old computes its values.
	for _, cm := range requires {
		_, text, _ := gosource.Directive(cm.Text)
		t, err := r.parse(cm, "requires", text, scope{Scope: r.info.Scopes[fn.Type], pos: fn.Body.Lbrace})
		if err != nil {
			return err
		}
		stmt, err := r.check(cm, "requires", name, t, nil)
		if err != nil {
			return err
		}
		body.WriteString(stmt)
	}
	var unlock ast.Expr
	if len(ensures) > 0 {
		unlock = r.firstUnlock(fn.Body, nil)
	}
	for _, cm := range ensures {
		stmt, err := r.ensures(fn, cm, name, recvName, unlock)
		if err != nil {
			return err
		}
		body.WriteString(stmt)
	}
	lbrace := fn.Body.Lbrace + 1
	r.inserts = append(r.inserts, insertion{r.tf.Offset(lbrace), 0, body.String() + r.at(lbrace)})
	return nil
}

// ensures turns an ensures directive into a deferred function
// that the caller registers first, so it runs after every other deferred
// call. It gets the parameters it uses at entry and pointers to the results it
// names. recvName is the name of the receiver, if any.
func (r *fileContracts) ensures(fn *ast.FuncDecl, cm *ast.Comment, name, recvName string, unlock ast.Expr) (string, error) {
	_, text, _ := gosource.Directive(cm.Text)
	x, err := r.parse(cm, "ensures", text, scope{Scope: r.info.Scopes[fn.Type], pos: fn.Body.Lbrace, old: true})
	if err != nil {
		return "", err
	}
	// old values become arguments of the deferred call, which Go
	// evaluates at the defer, on entry.
	_, infer := receiverBase(fn)
	infer = infer || r.hidesOld(x)
	param := func(name, typ string) string {
		if infer {
			return name
		}
		return name + " " + typ
	}
	var oldParams, oldArgs []string
	old := func(arg ast.Expr, src, code string, pos token.Pos) (string, error) {
		// Moving a constant into a variable can round it or truncate
		// a later shift. Leave it in its original expression context.
		if x.info.Types[arg].Value != nil {
			return "(" + code + ")", nil
		}
		t := types.Default(x.info.TypeOf(arg))
		if !copiesWhole(t) {
			return "", fmt.Errorf("%s: old(%s) would share memory with %s; save a number, bool, string or a struct or array of those, such as old(len(%s))", r.fs.Position(pos), src, t, src)
		}
		var missing, spelled string
		if !infer {
			spelled = types.TypeString(t, r.qualifier(r.file, &missing))
		}
		if missing != "" {
			return "", fmt.Errorf("%s: old(%s) has a type from %s, which this file does not import", r.fs.Position(pos), src, missing)
		}
		r.olds++
		name := fmt.Sprintf("schedtest_old%d", r.olds)
		if err := r.available(x, name, arg.Pos()); err != nil {
			return "", err
		}
		// A shift with a variable count can also depend on context.
		// Supply that type only when inference would change it, since
		// a parameter can hide the type name inside the function.
		if infer && hasShift(arg) {
			at := r.visible(x.in)
			// Infer from the same expression that passed type checking.
			// The source can include lock methods such as wg.Count that
			// only exist after substituting their stand-in variables.
			inferred := &types.Info{Types: map[ast.Expr]types.TypeAndValue{}}
			err := types.CheckExpr(token.NewFileSet(), r.pkg, at, arg, inferred)
			if err != nil || !types.Identical(types.Default(inferred.TypeOf(arg)), t) {
				spelled = types.TypeString(t, r.qualifier(r.file, &missing))
				tv, err := types.Eval(token.NewFileSet(), r.pkg, at, spelled)
				if err != nil || !tv.IsType() || !types.Identical(tv.Type, t) {
					return "", fmt.Errorf("%s: cannot name the type %s of old(%s) in this function", r.fs.Position(pos), t, src)
				}
				code = "(" + spelled + ")(" + code + ")"
			}
		}
		oldParams = append(oldParams, param(name, spelled))
		oldArgs = append(oldArgs, r.at(pos)+code)
		return name, nil
	}
	stmt, err := r.check(cm, "ensures", name, x, old)
	if err != nil {
		return "", err
	}
	if err := r.unguarded(fn, cm, x, unlock); err != nil {
		return "", err
	}
	var params, args []string
	for _, field := range fn.Type.Params.List {
		typ := field.Type
		typText := r.text(typ)
		if ell, ok := typ.(*ast.Ellipsis); ok {
			typText = "[]" + r.text(ell.Elt)
		}
		for _, id := range field.Names {
			if id.Name == "_" || !x.uses[r.info.Scopes[fn.Type].Lookup(id.Name)] {
				continue
			}
			params = append(params, param(id.Name, typText))
			args = append(args, id.Name)
		}
	}
	if fn.Type.Results != nil {
		for _, field := range fn.Type.Results.List {
			for _, id := range field.Names {
				if id.Name == "_" || !x.uses[r.info.Scopes[fn.Type].Lookup(id.Name)] {
					continue
				}
				params = append(params, param(id.Name, "*"+r.text(field.Type)))
				args = append(args, "&"+id.Name)
			}
		}
	}
	params, args = append(params, oldParams...), append(args, oldArgs...)
	r.count++
	gen := fmt.Sprintf("schedtest_ensures%d", r.count)
	if err := r.stubs(x, "schedtest_contractUnwinding", "schedtest_contractBegin"); err != nil {
		return "", err
	}
	typeParams, typeArgs := "", ""
	if fn.Type.TypeParams != nil {
		// Nothing can name a blank type parameter, so the check does not
		// depend on it.
		var decls, names []string
		for _, field := range fn.Type.TypeParams.List {
			var some []string
			for _, id := range field.Names {
				if id.Name != "_" {
					some = append(some, id.Name)
				}
			}
			if len(some) > 0 {
				decls = append(decls, strings.Join(some, ", ")+" "+r.text(field.Type))
				names = append(names, some...)
			}
		}
		if len(names) > 0 {
			typeParams = "[" + strings.Join(decls, ", ") + "]"
			typeArgs = "[" + strings.Join(names, ", ") + "]"
		}
	}
	// Adding a method to the receiver could make it implement an
	// interface. Pass the receiver as an ordinary argument instead.
	body := "if schedtest_contractUnwinding() || !schedtest_contractBegin(" + gosource.Bool(false) + ") { return }; " + stmt
	var register string
	if infer {
		// Only the method can name its receiver type parameters, and
		// hidesOld found a type that the signature of a new function
		// cannot name. Infer the capture types here, since parameters and
		// results can hide the type names and imports used in the
		// signature of fn.
		if x.uses[r.info.Scopes[fn.Type].Lookup(recvName)] {
			params = append(params, recvName)
			args = append(args, recvName)
		}
		register = "defer func() { " + body + " }();"
		if len(params) > 0 {
			register = "{ " + strings.Join(params, ", ") + " := " + strings.Join(args, ", ") + "; " + register + " };"
		}
	} else {
		if err := r.available(x, gen, token.NoPos); err != nil {
			return "", err
		}
		if fn.Recv != nil {
			params = append([]string{recvName + " " + r.text(fn.Recv.List[0].Type)}, params...)
			args = append([]string{recvName}, args...)
		}
		fmt.Fprintf(&r.appended, "\nfunc %s%s(%s) {\n\t%s\n}\n", gen, typeParams, strings.Join(params, ", "), body)
		register = fmt.Sprintf("defer %s%s(%s);", gen, typeArgs, strings.Join(args, ", "))
	}
	if len(oldArgs) > 0 {
		if err := r.stubs(x, "schedtest_contractEnd"); err != nil {
			return "", err
		}
		register = "if schedtest_contractBegin(" + gosource.Bool(true) + ") { " + register + " schedtest_contractEnd() };"
	}
	return register, nil
}

// hidesOld reports whether a function declared with the type parameters
// around t would give the name of the type of an old value another meaning.
// Its parameters hide nothing there, since their scope is the body.
func (r *fileContracts) hidesOld(t *typed) bool {
	at := token.NoPos
	for _, call := range t.olds {
		arg := call.Args[0]
		if t.info.Types[arg].Value != nil {
			continue
		}
		typ := types.Default(t.info.TypeOf(arg))
		var missing string
		spelled := types.TypeString(typ, r.qualifier(r.file, &missing))
		if missing != "" || !copiesWhole(typ) {
			continue // an error, see old in ensures
		}
		if !at.IsValid() {
			at = r.signature(t.in)
		}
		tv, err := types.Eval(token.NewFileSet(), r.pkg, at, spelled)
		if err != nil || !tv.IsType() || !types.Identical(tv.Type, typ) {
			return true
		}
	}
	return false
}

func hasShift(x ast.Expr) bool {
	for node := range ast.Preorder(x) {
		if op, ok := node.(*ast.BinaryExpr); ok && (op.Op == token.SHL || op.Op == token.SHR) {
			return true
		}
	}
	return false
}

// local reports whether cm is in the doc comment of a type declared inside
// a function.
func local(file *ast.File, cm *ast.Comment) bool {
	found := false
	ast.Inspect(file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.File:
			return true
		case *ast.DeclStmt:
			gd := n.Decl.(*ast.GenDecl)
			for _, spec := range gd.Specs {
				if ts, ok := spec.(*ast.TypeSpec); ok {
					if doc := gosource.TypeDoc(gd, ts); doc != nil && slices.Contains(doc.List, cm) {
						found = true
					}
				}
			}
		}
		return n != nil && n.Pos() <= cm.Slash && cm.Slash < n.End()
	})
	return found
}

// invariant adds a function that checks the invariant directives of a type.
func (r *fileContracts) invariant(gd *ast.GenDecl, ts *ast.TypeSpec) error {
	doc := gosource.TypeDoc(gd, ts)
	if doc == nil {
		return nil
	}
	// A name without a letter, such as _9, leaves no name for the receiver.
	letter := strings.IndexFunc(ts.Name.Name, unicode.IsLetter)
	recv := "_"
	if letter >= 0 {
		first, _ := utf8.DecodeRuneInString(ts.Name.Name[letter:])
		recv = string(unicode.ToLower(first))
	}
	var body strings.Builder
	for _, cm := range doc.List {
		if kind(cm) != "invariant" {
			continue
		}
		r.attached[cm] = true
		if ts.TypeParams != nil {
			return fmt.Errorf("%s: invariants of generic types are not supported yet", r.fs.Position(cm.Slash))
		}
		// Each invariant belongs to one named type in this package.
		if ts.Name.Name == "_" {
			return fmt.Errorf("%s: an invariant cannot be on _, since no value has that type", r.fs.Position(cm.Slash))
		}
		t := r.pkg.Scope().Lookup(ts.Name.Name).Type()
		if named, ok := types.Unalias(t).(*types.Named); !ok || named.Obj().Pkg() != r.pkg || named.TypeArgs().Len() > 0 {
			return fmt.Errorf("%s: an invariant cannot be on %s, which stands for %s", r.fs.Position(cm.Slash), ts.Name.Name, types.TypeString(types.Unalias(t), types.RelativeTo(r.pkg)))
		}
		switch t.Underlying().(type) {
		case *types.Pointer, *types.Interface:
			return fmt.Errorf("%s: an invariant cannot be on a pointer or interface type", r.fs.Position(cm.Slash))
		}
		named := types.Unalias(t).(*types.Named).Obj()
		if other, ok := r.checked[named]; ok && other != ts {
			return fmt.Errorf("%s: %s and %s are one type, which has invariants at %s; put all of them there", r.fs.Position(cm.Slash), other.Name.Name, ts.Name.Name, r.fs.Position(other.Pos()))
		}
		r.checked[named] = ts
		in := scope{Scope: r.info.Scopes[r.file], pos: ts.Pos()}
		if recv != "_" {
			in.recv = types.NewVar(token.NoPos, r.pkg, recv, types.NewPointer(t))
		}
		_, text, _ := gosource.Directive(cm.Text)
		x, err := r.parse(cm, "invariant", text, in)
		if err != nil {
			return r.hidden(err, cm, text, in)
		}
		stmt, err := r.check(cm, "invariant", ts.Name.Name, x, nil)
		if err != nil {
			return err
		}
		for _, state := range x.states {
			if state.stub == "schedtest_Held" || state.stub == "schedtest_RHeld" {
				return fmt.Errorf("%s: an invariant has no current actor to ask Held or RHeld about", r.fs.Position(cm.Slash))
			}
		}
		body.WriteString(stmt)
	}
	if body.Len() > 0 {
		fmt.Fprintf(&r.appended, "\nfunc %s%s(%s *%s) {\n\t%s\n}\n", InvariantPrefix, ts.Name.Name, recv, ts.Name.Name, body.String())
	}
	return nil
}

// hidden returns err, the reason why an invariant is not valid. If it is
// valid without its receiver, which hides something of the package with the
// same name, the error says so.
func (r *fileContracts) hidden(err error, cm *ast.Comment, text string, in scope) error {
	te, ok := errors.AsType[*typeError](err)
	if !ok || in.recv == nil {
		return err
	}
	_, obj := in.LookupParent(in.recv.Name(), in.pos)
	recv := in.recv.Name()
	in.recv = nil
	if _, other := r.parse(cm, "invariant", text, in); obj == nil || other != nil {
		return err
	}
	return fmt.Errorf("%s: invariant: %s, because the receiver %s hides %s", te.pos, te.msg, recv, types.ObjectString(obj, types.RelativeTo(r.pkg)))
}

// assert replaces an assert comment with its check.
func (r *fileContracts) assert(cm *ast.Comment) error {
	place, err := r.bodyPlace(cm)
	if err != nil {
		return err
	}
	_, text, _ := gosource.Directive(cm.Text)
	t, err := r.parse(cm, "assert", text, scope{Scope: place.scope, pos: cm.Slash})
	if err != nil {
		return err
	}
	stmt, err := r.check(cm, "assert", contractName(place.fn), t, nil)
	if err != nil {
		return err
	}
	r.inserts = append(r.inserts, insertion{r.tf.Offset(cm.Slash), len(cm.Text), stmt})
	return nil
}

// snapshot replaces a snapshot comment with a variable of its name, so Go
// finds a use out of its scope and a snapshot without a use. The rest of the
// program cannot use the variable, because it compiles without it.
func (r *fileContracts) snapshot(cm *ast.Comment) error {
	place, err := r.bodyPlace(cm)
	if err != nil {
		return err
	}
	fail := func(pos token.Pos, format string, args ...any) error {
		return fmt.Errorf("%s: snapshot: %s", r.fs.Position(pos), fmt.Sprintf(format, args...))
	}
	_, args, _ := gosource.Directive(cm.Text)
	name, text, ok := gosource.Snapshot(args)
	if !ok {
		return fail(cm.Slash, "want //schedtest:snapshot name = expression")
	}
	at := cm.Slash + token.Pos(strings.Index(cm.Text, args))
	if name == "_" || strings.HasPrefix(name, "schedtest_") {
		return fail(at, "%s cannot be its name", name)
	}
	_, obj := place.scope.LookupParent(name, cm.Slash)
	if obj == nil {
		// Go would find the other declaration to be the wrong one.
		obj = place.scope.Lookup(name)
	}
	if obj != nil {
		where := "is predeclared"
		if obj.Pos().IsValid() {
			where = "is already declared at " + r.fs.Position(obj.Pos()).String()
		}
		return fail(at, "%s %s", name, where)
	}
	x, err := r.parse(cm, "snapshot", text, scope{Scope: place.scope, pos: cm.Slash})
	if err != nil {
		return err
	}
	code, err := r.code(x, nil)
	if err != nil {
		return err
	}
	tv := x.info.Types[x.checked]
	if !tv.IsValue() {
		return fail(x.start, "%s is not a value", x.src)
	}
	t := types.Default(tv.Type)
	if !copiesWhole(t) {
		return fail(x.start, "%s would share memory with %s; save a number, bool, string or a struct or array of those, such as a field or a length", name, types.TypeString(t, types.RelativeTo(r.pkg)))
	}
	if err := r.stubs(x, "schedtest_snapshotBegin", "schedtest_snapshotEnd"); err != nil {
		return err
	}
	v := types.NewVar(at, r.pkg, name, t)
	place.scope.Insert(v)
	r.snapshots[v] = true
	r.inserts = append(r.inserts, insertion{r.tf.Offset(cm.Slash), len(cm.Text), fmt.Sprintf(
		"%[1]sschedtest_snapshotBegin(%[2]d); %[3]s%[4]s := %[5]s%[6]s; %[1]sschedtest_snapshotEnd(%[2]d);",
		r.at(cm.Slash), len(r.snapshots), r.at(at), name, r.at(x.start), code)})
	return nil
}

// copiesWhole reports whether assigning a value of type t copies all of
// it.
func copiesWhole(t types.Type) bool { return copies(t, nil) }

// A type parameter copies when all the types it allows do. Track enclosing
// parameters in within because a constraint can mention its own parameter.
func copies(t types.Type, within []*types.TypeParam) bool {
	// A constraint can mention the parameter that introduced it. Start
	// a fresh cache when entering one so cycle checks see the right path.
	known := make(map[types.Type]bool)
	var check func(types.Type) bool
	check = func(t types.Type) bool {
		if result, ok := known[t]; ok {
			return result
		}
		result := copiesType(t, within, check)
		known[t] = result
		return result
	}
	return check(t)
}

func copiesType(t types.Type, within []*types.TypeParam, check func(types.Type) bool) bool {
	if p, ok := types.Unalias(t).(*types.TypeParam); ok {
		return !slices.Contains(within, p) && copies(p.Underlying(), append(slices.Clip(within), p))
	}
	switch u := t.Underlying().(type) {
	case *types.Basic:
		return u.Kind() != types.UnsafePointer && u.Kind() != types.UntypedNil
	case *types.Array:
		return check(u.Elem())
	case *types.Struct:
		for f := range u.Fields() {
			if !check(f.Type()) {
				return false
			}
		}
		return true
	case *types.Interface:
		// Each embedded constraint limits the types, so one
		// whose terms all copy is enough.
		if len(within) > 0 {
			for e := range u.EmbeddedTypes() {
				if check(e) {
					return true
				}
			}
		}
	case *types.Union:
		var safe []*types.Term
		for term := range u.Terms() {
			if check(term.Type()) {
				safe = append(safe, term)
			}
		}
		if len(safe) == u.Len() {
			return true
		}
		// The other embeddings can exclude the remaining terms, as
		// comparable does for ~[]byte in ~int | ~[]byte.
		if len(safe) > 0 && len(within) > 0 {
			allowed := types.NewInterfaceType(nil, []types.Type{types.NewUnion(safe)}).Complete()
			return types.Satisfies(within[len(within)-1], allowed)
		}
	}
	return false
}

// qualifier spells packages by the names file imports them as. A type
// from a package the file does not import cannot be spelled there, so
// the qualifier records the package in missing.
func (c *Rewriter) qualifier(file *ast.File, missing *string) types.Qualifier {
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
	if id, _ := receiverBase(fn); id != nil {
		return id.Name + "." + fn.Name.Name
	}
	return fn.Name.Name
}

// receiverBase returns the type name and whether the receiver declares
// type parameters, including blank ones.
func receiverBase(fn *ast.FuncDecl) (*ast.Ident, bool) {
	if fn.Recv == nil {
		return nil, false
	}
	t := ast.Unparen(fn.Recv.List[0].Type)
	if ptr, ok := t.(*ast.StarExpr); ok {
		t = ast.Unparen(ptr.X)
	}
	base := t
	switch x := t.(type) {
	case *ast.IndexExpr:
		base = x.X
	case *ast.IndexListExpr:
		base = x.X
	}
	id, _ := ast.Unparen(base).(*ast.Ident)
	return id, base != t
}

// bodyPlace checks that an assert or a snapshot stands where a statement
// can, and locates it. The comment must be alone on its line, between two
// statements of a block or case clause, and not after a statement that
// control never gets past, where it could never run.
func (r *fileContracts) bodyPlace(cm *ast.Comment) (place, error) {
	pos := cm.Slash
	p := place{kind: kind(cm)}
	for _, decl := range r.file.Decls {
		if d, ok := decl.(*ast.GenDecl); ok && d.Tok == token.VAR && d.Pos() < pos && pos < d.End() {
			return p, fmt.Errorf("%s: schedtest:%s belongs inside a declared function, not in the value of a package variable", r.fs.Position(pos), p.kind)
		}
		if d, ok := decl.(*ast.FuncDecl); ok && d.Body != nil && d.Body.Lbrace < pos && pos < d.Body.Rbrace {
			p.fn, p.body, p.scope = d, d.Body, r.info.Scopes[d.Type]
		}
	}
	if p.fn == nil {
		return p, fmt.Errorf("%s: schedtest:%s belongs inside a function body", r.fs.Position(pos), p.kind)
	}
	line := r.tf.LineStart(r.tf.PositionFor(pos, false).Line)
	if len(bytes.TrimSpace(r.src[r.tf.Offset(line):r.tf.Offset(pos)])) != 0 {
		return p, fmt.Errorf("%s: schedtest:%s must be on its own line", r.fs.Position(pos), p.kind)
	}
	ast.PreorderStack(p.fn.Body, nil, func(n ast.Node, stack []ast.Node) bool {
		if pos < n.Pos() || n.End() <= pos {
			return false
		}
		if lit, ok := n.(*ast.FuncLit); ok {
			p.body, p.lists, p.scope = lit.Body, nil, r.info.Scopes[lit.Type]
			return true
		}
		block, ok := n.(*ast.BlockStmt)
		if !ok {
			return true
		}
		// The body of a function has the scope of its type.
		if scope := r.info.Scopes[block]; scope != nil {
			p.scope = scope
		}
		list := &block.List
		if clauseBlock(stack) {
			list = nil // only the clauses have statement lists
		}
		// A clause ends at its last statement, but a comment after it up
		// to the next clause still belongs to its body.
		for _, stmt := range block.List {
			switch clause := stmt.(type) {
			case *ast.CaseClause:
				if clause.Colon < pos {
					list, p.scope = &clause.Body, r.info.Scopes[clause]
				}
			case *ast.CommClause:
				if clause.Colon < pos {
					list, p.scope = &clause.Body, r.info.Scopes[clause]
				}
			}
		}
		if list != nil {
			p.lists = append(p.lists, list)
		}
		return true
	})
	if len(p.lists) == 0 {
		// Between the parameters of a function literal.
		return p, fmt.Errorf("%s: schedtest:%s must be a statement of its own", r.fs.Position(pos), p.kind)
	}
	list := *p.lists[len(p.lists)-1]
	for _, stmt := range list {
		if stmt.Pos() < pos && pos < stmt.End() {
			return p, fmt.Errorf("%s: schedtest:%s must be a statement of its own", r.fs.Position(pos), p.kind)
		}
	}
	return p, r.follow(&p, cm)
}

// unlocks reports whether sel selects a method that releases a lock. That
// is a method Unlock or RUnlock like the ones in sync, whatever else its
// type can do, since the type may leave the locking to the mutex inside it.
func (c *Rewriter) unlocks(sel *ast.SelectorExpr) bool {
	s := c.info.Selections[sel]
	return s != nil && strings.HasSuffix(sel.Sel.Name, "Unlock") && lockSignature(s.Obj())
}

// lockSignature reports whether obj is a method that locks or unlocks like
// the ones in sync, without parameters and results.
func lockSignature(obj types.Object) bool {
	fn, ok := obj.(*types.Func)
	if !ok || fn.Signature().Params().Len() > 0 || fn.Signature().Results().Len() > 0 {
		return false
	}
	switch fn.Name() {
	case "Lock", "Unlock", "RLock", "RUnlock":
		return true
	}
	return false
}

// variable returns the declaration of the variable or field that x names
// or that holds the element x, or token.NoPos.
func (c *Rewriter) variable(x ast.Expr) token.Pos {
	for {
		switch e := x.(type) {
		case *ast.ParenExpr:
			x = e.X
		case *ast.StarExpr:
			x = e.X
		case *ast.IndexExpr:
			x = e.X
		case *ast.SelectorExpr:
			x = e.Sel
		case *ast.Ident:
			if obj := c.info.Uses[e]; obj != nil {
				return obj.Pos()
			}
			return e.Pos()
		default:
			return token.NoPos
		}
	}
}

// syncType returns the qualified name of a type from package sync, such as
// sync.Mutex, or an empty string.
func syncType(t types.Type) string {
	if n, ok := types.Unalias(t).(*types.Named); ok && n.Obj().Pkg() != nil && n.Obj().Pkg().Path() == "sync" {
		return "sync." + n.Obj().Name()
	}
	return ""
}
