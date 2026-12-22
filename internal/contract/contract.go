// Package contract turns contract directives in Go source, such as
// //schedtest:requires, into Go code that the interpreter runs. It only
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
	"go/version"
	"iter"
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
	switch name, _, _ := gosource.Directive(cm.Text); name {
	case "requires", "ensures", "assert", "snapshot", "invariant", "lockorder":
		return name
	}
	return ""
}

// InvariantMethod names the method that checks the invariants of a type.
const InvariantMethod = "schedtest_invariant"

// WhyPrefix begins the name of a variable that says why old has no value from
// the start of a call.
const WhyPrefix = "schedtest_why"

// NoStart is the reason that old has no value from the start of a call when
// the interpreter found that a lock is always held at the asserts. A Wait
// can still release the lock of another goroutine.
const NoStart = "old needs the value from the start of the function, which is not saved because a lock is always held; does Wait run without its lock?"

// SnapshotPrefix begins the name of a variable that holds the value of a
// snapshot until the contract that computes it ends.
const SnapshotPrefix = "schedtest_snapshot"

// stubs declares the calls that contract code makes. The interpreter runs
// them as intrinsics, except for schedtest_lockBefore and schedtest_lockBy,
// which its analysis reads, and schedtest_oldThen. schedtest_contract fails the run with the
// message when the condition is false, naming the caller when the first
// flag is true. The second flag says that the condition uses old values or
// snapshots.
//
// A contract runs between schedtest_contractBegin and either
// schedtest_contract or schedtest_contractEnd. In between it cannot change
// the program. schedtest_contractBegin returns false inside another
// contract, which leaves the inner one out, and schedtest_contractEnd takes
// its result.
//
// schedtest_snapshot returns its argument, the value of the variable that a
// snapshot declares. Storing its result is no step of the program.
//
// The stubs with old in their name save and load the values of old in a
// function that takes locks. schedtest_oldStart and schedtest_oldTaken start
// a contract that computes one, like schedtest_contractBegin, and
// schedtest_oldEntry, schedtest_oldSave and schedtest_oldMissing end it. See
// model_old.go.
//
// The stubs from schedtest_Held to schedtest_Waiters read lock state for
// the methods that contracts can call on sync values, see lockStateStubs.
const stubs = `func schedtest_contract(bool, string, bool, bool) {}
func schedtest_contractUnwinding() bool { return false }
func schedtest_contractBegin() bool { return true }
func schedtest_contractEnd(bool) {}
func schedtest_snapshot[T any](x T) T { return x }
func schedtest_Held[T any](*T) bool { return false }
func schedtest_RHeld[T any](*T) bool { return false }
func schedtest_MutexLocked[T any](*T) bool { return false }
func schedtest_RWMutexLocked[T any](*T) bool { return false }
func schedtest_Readers[T any](*T) int { return 0 }
func schedtest_Count[T any](*T) int { return 0 }
func schedtest_Done[T any](*T) bool { return false }
func schedtest_Waiters[T any](*T) int { return 0 }
func schedtest_oldStart(int) bool { return true }
func schedtest_oldEntry[T any](x T) (T, string) { return x, "" }
func schedtest_oldTaken(int, string, bool) bool { return true }
func schedtest_oldSave[T any](int, T) bool { return true }
func schedtest_oldMissing(int, string) bool { return true }
func schedtest_oldLoad[T any](_ int, _ string, x T) T { return x }
func schedtest_oldThen[T any](_ bool, x T) T { return x }
func schedtest_lockBefore(string, string, string, string, string) {}
func schedtest_lockBy(string, string, string, string) {}
`

// Operations maps each stub that the interpreter runs to the name of its
// operation.
var Operations = map[string]string{
	"schedtest_contract":          "check",
	"schedtest_contractUnwinding": "unwinding",
	"schedtest_contractBegin":     "begin",
	"schedtest_contractEnd":       "end",
	"schedtest_snapshot":          "snapshot",
	"schedtest_oldStart":          "oldStart",
	"schedtest_oldEntry":          "oldEntry",
	"schedtest_oldTaken":          "oldTaken",
	"schedtest_oldSave":           "oldSave",
	"schedtest_oldMissing":        "oldMissing",
	"schedtest_oldLoad":           "oldLoad",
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
	fs    *token.FileSet
	pkg   *types.Package // the package checked without its contracts
	info  *types.Info    // types, uses and selections from that check
	files []*ast.File    // the files of that check
	// guarded holds the fields that a lock guards, see guardedFields.
	guarded [][]*types.Var
	count   int // generated functions so far, for unique names
	olds    int // saved old values so far, for unique names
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
func splice(src string, edits []insertion) string {
	slices.SortStableFunc(edits, func(a, b insertion) int { return a.offset - b.offset })
	var out strings.Builder
	at := 0
	for _, e := range edits {
		out.WriteString(src[at:e.offset])
		out.WriteString(e.text)
		at = e.offset + e.cut
	}
	out.WriteString(src[at:])
	return out.String()
}

// fileContracts rewrites the contracts of one file.
type fileContracts struct {
	*Rewriter
	tf   *token.File
	file *ast.File
	src  []byte
	// attached marks the comments whose place in a doc comment is right.
	attached map[*ast.Comment]bool
	inserts  []insertion
	appended strings.Builder                // declarations for the end of the file
	sites    map[*ast.BlockStmt][]*lockSite // see lockSites
}

// Rewrite returns src with its contracts as Go code. file must be one of the
// files given to New, parsed from src with its comments, since the types of
// that check belong to its nodes.
func (c *Rewriter) Rewrite(file *ast.File, src []byte) ([]byte, error) {
	r := &fileContracts{Rewriter: c, tf: c.fs.File(file.Pos()), file: file, src: src, attached: map[*ast.Comment]bool{}, sites: map[*ast.BlockStmt][]*lockSite{}}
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
	r.saveOlds()
	// requires was added first, so it runs before an assert saves its old
	// values on entry.
	out := splice(string(src), r.inserts) + r.appended.String()
	for stub := range strings.Lines(stubs) {
		name, _, _ := strings.Cut(strings.TrimPrefix(stub, "func "), "(")
		name, _, _ = strings.Cut(name, "[")
		if !c.stubbed[name] && strings.Contains(out, name+"(") {
			c.stubbed[name] = true
			out += "\n" + stub
		}
	}
	return []byte(out), nil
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

// scope is where the expression of a contract stands.
type scope struct {
	pos token.Pos // a position inside the function or type
	// An invariant's receiver exists in no scope of the package checked
	// without contracts. An expression of its type replaces it while typing
	// lock state receivers.
	recv, recvValue string
	place           *place // of an assert or a snapshot
}

// parse parses the expression that ends the comment cm. It returns the
// expression without a comment after it, which would hide the code that the
// rewrite adds, and where it starts in the file.
func (r *fileContracts) parse(cm *ast.Comment, kind, expr string) (string, ast.Expr, token.Pos, error) {
	start := cm.Slash + token.Pos(len(strings.TrimSpace(cm.Text))-len(expr))
	parsed, err := parser.ParseExpr(expr)
	if list, ok := errors.AsType[scanner.ErrorList](err); ok && len(list) > 0 {
		return "", nil, 0, fmt.Errorf("%s: %s: %s", r.fs.Position(start+token.Pos(list[0].Pos.Column-1)), kind, list[0].Msg)
	} else if err != nil {
		return "", nil, 0, fmt.Errorf("%s: %s: %v", r.fs.Position(start), kind, err)
	}
	return expr[:parsed.End()-1], parsed, start, nil
}

// check turns the contract in cm into a statement that fails the run when
// it does not hold, and returns its expression too. name is the function
// or type that failures report.
func (r *fileContracts) check(cm *ast.Comment, kind, name string, in scope, old oldFunc) (string, ast.Expr, error) {
	_, expr, _ := gosource.Directive(cm.Text)
	expr, parsed, start, err := r.parse(cm, kind, expr)
	if err != nil {
		return "", nil, err
	}
	pos := r.fs.Position(cm.Slash)
	msg := fmt.Sprintf("%s:%d: %s %s %s", filepath.Base(pos.Filename), pos.Line, name, kind, expr)
	usesOld := in.place != nil && r.usesSnapshot(parsed, *in.place, in.pos) != ""
	if save := old; save != nil {
		old = func(src, code string, pos token.Pos) (string, error) {
			usesOld = true
			return save(src, code, pos)
		}
	}
	code, err := r.code(expr, parsed, start, in, r.at, old)
	if err != nil {
		return "", nil, err
	}
	if kind != "invariant" {
		msg = kind + " failed at " + msg
	}
	stmt := fmt.Sprintf("%sschedtest_contract(%s%s, %s, %t, %t);", r.at(cm.Slash), r.at(start), code, strconv.Quote(msg), kind == "requires", usesOld)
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
	for _, cm := range requires {
		stmt, _, err := r.check(cm, "requires", name, scope{pos: fn.Body.Lbrace}, nil)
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
	stmt, expr, err := r.check(cm, "ensures", name, scope{pos: fn.Body.Lbrace}, old)
	if err != nil {
		return "", err
	}
	if err := r.unguarded(fn, cm); err != nil {
		return "", err
	}
	mentioned := map[string]bool{}
	for id := range names(expr) {
		mentioned[id.Name] = true
	}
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

// invariant adds a method that checks the invariant directives of a type.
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
		// The check is a method, so the type must be one that can have them.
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
		in := scope{pos: ts.Pos(), recv: recv, recvValue: "(*" + ts.Name.Name + ")(nil)"}
		stmt, parsed, err := r.check(cm, "invariant", ts.Name.Name, in, nil)
		if err != nil {
			return err
		}
		if err := r.hidden(cm, parsed, in, ts.Name.Name); err != nil {
			return err
		}
		if strings.Contains(stmt, "schedtest_Held(") || strings.Contains(stmt, "schedtest_RHeld(") {
			return fmt.Errorf("%s: an invariant has no current actor to ask Held or RHeld about", r.fs.Position(cm.Slash))
		}
		body.WriteString(stmt)
	}
	if body.Len() > 0 {
		fmt.Fprintf(&r.appended, "\nfunc (%s *%s) %s() {\n\t%s\n}\n", recv, ts.Name.Name, InvariantMethod, body.String())
	}
	return nil
}

// hidden rejects the invariant x in cm when it is valid only without its
// receiver, which hides something of the package with the same name. The
// check after the rewrite would not say so.
func (r *fileContracts) hidden(cm *ast.Comment, x ast.Expr, in scope, name string) error {
	_, obj := r.pkg.Scope().Innermost(in.pos).LookupParent(in.recv, in.pos)
	if obj == nil {
		return nil
	}
	_, text, _ := gosource.Directive(cm.Text)
	start := cm.Slash + token.Pos(strings.LastIndex(cm.Text, text))
	text = text[:x.End()-1]
	lit := fmt.Sprintf("func(%s *%s) bool { return %s }", in.recv, name, r.plain(text, in))
	_, err := types.Eval(token.NewFileSet(), r.pkg, in.pos, lit)
	if err == nil {
		return nil
	}
	lit = fmt.Sprintf("func() bool { return %s }", r.plain(text, scope{pos: in.pos}))
	if _, other := types.Eval(token.NewFileSet(), r.pkg, in.pos, lit); other != nil {
		return nil
	}
	for id := range names(x) {
		if id.Name == in.recv {
			start += id.Pos() - 1
			break
		}
	}
	return fmt.Errorf("%s: invariant: %s, because the receiver %s hides %s", r.fs.Position(start), message(err), in.recv, types.ObjectString(obj, types.RelativeTo(r.pkg)))
}

// message returns the text of an error of types.Eval without a position, which
// is not one in the file.
func message(err error) string {
	if te, ok := errors.AsType[types.Error](err); ok {
		return te.Msg
	}
	return err.Error()
}

// assert replaces an assert comment with its check.
func (r *fileContracts) assert(cm *ast.Comment) error {
	place, err := r.bodyPlace(cm)
	if err != nil {
		return err
	}
	old := func(src, code string, pos token.Pos) (string, error) {
		if x, err := parser.ParseExpr(src); err == nil {
			if name := r.usesSnapshot(x, place, cm.Slash); name != "" {
				return "", fmt.Errorf("%s: old(%s) needs a value from before the snapshot %s", r.fs.Position(pos), src, name)
			}
		}
		t, err := r.oldType(src, pos, cm.Slash)
		if err != nil {
			return "", err
		}
		sites, start := r.lockSites(place.body), place.body.Lbrace+1
		if v := r.pkg.GoVersion(); len(sites) > 0 && v != "" && version.Compare(v, "go1.18") < 0 {
			// The stubs are generic.
			return "", fmt.Errorf("%s: old in a function that takes locks needs go 1.18 or later in go.mod, not %s", r.fs.Position(pos), strings.TrimPrefix(v, "go"))
		}
		r.olds++
		name, why := fmt.Sprintf("schedtest_old%d", r.olds), fmt.Sprintf("%s%d", WhyPrefix, r.olds)
		code = r.at(pos) + code
		at := r.fs.Position(cm.Slash)
		another := func(name, where string) string {
			return fmt.Sprintf("%s:%d: old(%s) means another %s %s", filepath.Base(at.Filename), at.Line, src, name, where)
		}
		saved := 0
		for _, s := range sites {
			save := lockSave{number: r.olds, code: code}
			if other := r.renamed(src, s.after, cm.Slash); other != "" {
				line := fmt.Sprintf("after the lock at line %d", r.fs.Position(s.after).Line)
				save.code, save.missing = "", another(other, line)
			} else {
				saved++
			}
			s.saves = append(s.saves, save)
		}
		missing := ""
		spelled := types.TypeString(t, r.qualifier(r.file, &missing))
		declared := func(at token.Pos) bool {
			tv, err := types.Eval(r.fs, r.pkg, at, spelled)
			return missing == "" && err == nil && tv.IsType() && types.Identical(tv.Type, t)
		}
		if other := r.renamed(src, place.body.Lbrace, cm.Slash); other != "" {
			if saved == 0 || !declared(cm.Slash) {
				return "", fmt.Errorf("%s: old(%s) means another %s at the start of the function, and no lock statement has a value to save", r.fs.Position(pos), src, other)
			}
			reason := strconv.Quote(another(other, "at the start of the function"))
			return fmt.Sprintf("schedtest_oldLoad(%d, %s, *new(%s))", r.olds, reason, spelled), nil
		}
		// Within another contract the assert does not run, so x may be
		// unsafe to evaluate. Skipping it takes a declaration with a type.
		text := ""
		switch began := fmt.Sprintf("schedtest_began%d", r.olds); {
		case len(sites) > 0 && declared(place.body.Lbrace):
			text = fmt.Sprintf("var %s %s; var %s = %q; if schedtest_oldStart(%d) { %s, %s = schedtest_oldEntry(%s) };", name, spelled, why, NoStart, r.olds, name, why, code)
		case len(sites) > 0:
			// The interpreter cannot leave out this one, so its number is 0.
			text = fmt.Sprintf("schedtest_oldStart(0); %s, %s := schedtest_oldEntry(%s);", name, why, code)
		case declared(place.body.Lbrace):
			text = "var " + name + " " + spelled + "; if schedtest_contractBegin() { " + name + " = " + code + "; schedtest_contractEnd(true) };"
		default:
			text = began + " := schedtest_contractBegin(); " + name + " := " + code + "; schedtest_contractEnd(" + began + ");"
		}
		r.inserts = append(r.inserts, insertion{r.tf.Offset(start), 0, text + r.at(start)})
		if len(sites) > 0 {
			return fmt.Sprintf("schedtest_oldLoad(%d, %s, %s)", r.olds, why, name), nil
		}
		return name, nil
	}
	stmt, _, err := r.check(cm, "assert", contractName(place.fn), scope{pos: cm.Slash, place: &place}, old)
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
	if v := r.pkg.GoVersion(); v != "" && version.Compare(v, "go1.18") < 0 {
		// The stub is generic.
		return fail(at, "needs go 1.18 or later in go.mod, not %s", strings.TrimPrefix(v, "go"))
	}
	expr, parsed, start, err := r.parse(cm, "snapshot", text)
	if err != nil {
		return err
	}
	in := scope{pos: cm.Slash, place: &place}
	code, err := r.code(expr, parsed, start, in, r.at, nil)
	if err != nil {
		return err
	}
	tv, err := place.eval(r.pkg, cm.Slash, r.plain(expr, in))
	if err != nil {
		return fail(start, "%s", message(err))
	}
	if !tv.IsValue() {
		return fail(start, "%s is not a value", expr)
	}
	t := types.Default(tv.Type)
	if !copies(t, true, nil) {
		return fail(start, "%s would share memory with %s; save a number, bool, string or a struct or array of those, such as a field or a length", name, types.TypeString(t, types.RelativeTo(r.pkg)))
	}
	// The variable is declared also where another contract calls the
	// function, which does not compute the value. That takes a type.
	missing := ""
	spelled := types.TypeString(t, r.qualifier(r.file, &missing))
	if missing != "" {
		return fail(start, "%s has a type from %s, which this file does not import", expr, missing)
	}
	if tv, err := place.eval(r.pkg, cm.Slash, spelled); err != nil || !tv.IsType() || !types.Identical(tv.Type, t) {
		return fail(start, "%s has the type %s, which has another meaning here", expr, spelled)
	}
	v := types.NewVar(at, r.pkg, name, t)
	place.scope.Insert(v)
	r.snapshots[v] = true
	saved := fmt.Sprintf("%s%d", SnapshotPrefix, len(r.snapshots))
	r.inserts = append(r.inserts, insertion{r.tf.Offset(cm.Slash), len(cm.Text), fmt.Sprintf(
		"%[1]svar %[2]s %[3]s; if schedtest_contractBegin() { %[2]s = %[4]s%[5]s; schedtest_contractEnd(true) }; %[6]s%[7]s := schedtest_snapshot(%[2]s);",
		r.at(cm.Slash), saved, spelled, r.at(start), code, r.at(at), name)})
	return nil
}

// usesSnapshot returns the name of a snapshot that x uses at pos, or an empty
// string.
func (r *fileContracts) usesSnapshot(x ast.Expr, p place, pos token.Pos) string {
	for id := range names(x) {
		if _, obj := p.scope.LookupParent(id.Name, pos); obj != nil && r.snapshots[obj] {
			return id.Name
		}
	}
	return ""
}

// eval returns the type of an expression at pos, which types.Eval does not
// find after the last statement of a case clause. It knows the snapshots
// before pos.
func (p place) eval(pkg *types.Package, pos token.Pos, expr string) (types.TypeAndValue, error) {
	seen := types.NewPackage(pkg.Path(), pkg.Name())
	for scope := p.scope; scope != nil && scope != types.Universe; scope = scope.Parent() {
		for _, name := range scope.Names() {
			if _, obj := p.scope.LookupParent(name, pos); obj != nil {
				seen.Scope().Insert(obj)
			}
		}
	}
	return types.Eval(token.NewFileSet(), seen, token.NoPos, expr)
}

// oldFunc arranges for the value of x to be saved for one old(x) in a
// contract and returns the name that stands in for the call. src is x as
// written, code is x with its lock state calls replaced, and pos is where
// x starts in the file.
type oldFunc func(src, code string, pos token.Pos) (string, error)

// lockState returns the stub that stands in for a call of a lock state
// method and the pointer to pass it. The stub is empty unless the
// receiver is one of the sync types in lockStateStubs and the type has no
// real method of that name. The pointer is empty when the receiver has no
// address. call is part of expr, parsed on its own.
func (c *Rewriter) lockState(expr string, call *ast.CallExpr, in scope) (stub, arg string) {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || len(call.Args) != 0 {
		return "", ""
	}
	recv := expr[sel.X.Pos()-1 : sel.X.End()-1]
	eval := func(expr string) (types.TypeAndValue, error) { return types.Eval(c.fs, c.pkg, in.pos, expr) }
	if in.place != nil {
		eval = func(expr string) (types.TypeAndValue, error) { return in.place.eval(c.pkg, in.pos, expr) }
	}
	tv, err := eval(in.substitute(recv))
	if err != nil || tv.Type == nil {
		return "", ""
	}
	t, arg := tv.Type, "&("+recv+")"
	if ptr, ok := t.Underlying().(*types.Pointer); ok {
		t, arg = ptr.Elem(), recv
	} else if !tv.Addressable() {
		arg = ""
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
func (c *Rewriter) plain(expr string, in scope) string {
	parsed, err := parser.ParseExpr(expr)
	if err != nil {
		return expr
	}
	var edits []insertion
	ast.Inspect(parsed, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		from, to := int(call.Pos())-1, int(call.End())-1
		if id, ok := call.Fun.(*ast.Ident); ok && id.Name == "old" {
			edits = append(edits, insertion{from, len("old"), ""})
			return true
		}
		switch stub, _ := c.lockState(expr, call, in); stub {
		case "":
			return true
		case "schedtest_Readers", "schedtest_Count", "schedtest_Waiters":
			edits = append(edits, insertion{from, to - from, "(func() int)(nil)()"})
		default:
			edits = append(edits, insertion{from, to - from, "(func() bool)(nil)()"})
		}
		return false
	})
	return splice(expr, edits)
}

// code turns a contract expression into Go code. It replaces each old(x)
// with the name that old returns, and each call of a lock state method
// with its stub, see lockState. Other calls stay, so the type checker
// reports a method that does not exist. start is the position of expr in
// the file. old is nil where old has no meaning.
func (c *Rewriter) code(expr string, parsed ast.Expr, start token.Pos, in scope, at func(token.Pos) string, old oldFunc) (string, error) {
	var edits []insertion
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
				code, err = c.code(src, x, start+token.Pos(arg.Pos()-1), in, at, nil)
				if err == nil {
					name, err = old(src, code, start+token.Pos(arg.Pos()-1))
				}
				edits = append(edits, insertion{from, to - from, name + at(start+token.Pos(to))})
			}
			return false
		}
		stub, arg := c.lockState(expr, call, in)
		if stub == "" {
			return true
		}
		if arg == "" {
			sel := call.Fun.(*ast.SelectorExpr)
			err = fmt.Errorf("%s: %s reads the mutex in place, and %s has no address", c.fs.Position(start+token.Pos(from)), sel.Sel.Name, expr[sel.X.Pos()-1:sel.X.End()-1])
			return false
		}
		if v := c.pkg.GoVersion(); v != "" && version.Compare(v, "go1.18") < 0 {
			// The stub is generic.
			err = fmt.Errorf("%s: %s needs go 1.18 or later in go.mod, not %s", c.fs.Position(start+token.Pos(from)), expr[from:to], strings.TrimPrefix(v, "go"))
			return false
		}
		edits = append(edits, insertion{from, to - from, stub + "(" + arg + ")" + at(start+token.Pos(to))})
		return false
	})
	if err != nil {
		return "", err
	}
	return splice(expr, edits), nil
}

// oldType returns the type of x where it is saved, and rejects a type
// whose copy would share memory with the original, so a later write
// would change the old value too.
func (c *Rewriter) oldType(src string, pos, from token.Pos) (types.Type, error) {
	tv, err := types.Eval(c.fs, c.pkg, from, c.plain(src, scope{pos: from}))
	if err != nil {
		return nil, fmt.Errorf("%s: old: %v", c.fs.Position(pos), err)
	}
	t := types.Default(tv.Type)
	if !copiesWhole(t) {
		return nil, fmt.Errorf("%s: old(%s) would share memory with %s; save a number, bool, string or a struct or array of those, such as old(len(%s))", c.fs.Position(pos), src, t, src)
	}
	return t, nil
}

// renamed returns an identifier in expr that names something else at from
// than at to, or an empty string.
func (c *Rewriter) renamed(expr string, from, to token.Pos) string {
	x, err := parser.ParseExpr(expr)
	if err != nil {
		return ""
	}
	at := func(name string, pos token.Pos) types.Object {
		_, obj := c.pkg.Scope().Innermost(pos).LookupParent(name, pos)
		return obj
	}
	for id := range names(x) {
		if at(id.Name, from) != at(id.Name, to) {
			return id.Name
		}
	}
	return ""
}

// names yields the identifiers in x that Go looks up in a scope. The field
// or method in a selector belongs to a type instead.
func names(x ast.Expr) iter.Seq[*ast.Ident] {
	return func(yield func(*ast.Ident) bool) {
		more := true
		var visit func(ast.Node) bool
		visit = func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.SelectorExpr:
				ast.Inspect(n.X, visit)
				return false
			case *ast.Ident:
				more = more && yield(n)
			}
			return more
		}
		ast.Inspect(x, visit)
	}
}

// copiesWhole reports whether assigning a value of type t copies all of
// it.
func copiesWhole(t types.Type) bool { return copies(t, false, nil) }

// copies is copiesWhole. With params, a type parameter copies when each type
// that it can stand for does. within holds the type parameters around t,
// because a constraint can mention its own.
func copies(t types.Type, params bool, within []*types.TypeParam) bool {
	if p, ok := types.Unalias(t).(*types.TypeParam); ok {
		if !params || slices.Contains(within, p) {
			return false
		}
		within = append(slices.Clip(within), p)
	}
	switch u := t.Underlying().(type) {
	case *types.Basic:
		return u.Kind() != types.UnsafePointer && u.Kind() != types.UntypedNil
	case *types.Array:
		return copies(u.Elem(), params, within)
	case *types.Struct:
		for f := range u.Fields() {
			if !copies(f.Type(), params, within) {
				return false
			}
		}
		return true
	case *types.Interface:
		// The constraint of a type parameter. Each element that it embeds
		// limits the types, so one that all copy is enough.
		return len(within) > 0 && slices.ContainsFunc(slices.Collect(u.EmbeddedTypes()), func(e types.Type) bool { return copies(e, params, within) })
	case *types.Union:
		return !slices.ContainsFunc(slices.Collect(u.Terms()), func(e *types.Term) bool { return !copies(e.Type(), params, within) })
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

// bodyPlace checks that an assert or a snapshot stands where a statement
// can, and locates it. The comment must be alone on its line, between two
// statements of a block or case clause, and not after a statement that
// control never gets past, where it could never run.
func (r *fileContracts) bodyPlace(cm *ast.Comment) (place, error) {
	pos := cm.Slash
	p := place{kind: kind(cm)}
	for _, decl := range r.file.Decls {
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
	ast.Inspect(p.fn.Body, func(n ast.Node) bool {
		if n == nil || pos < n.Pos() || n.End() <= pos {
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
		p.lists = append(p.lists, list)
		return true
	})
	if len(p.lists) == 0 {
		// Between the parameters of a function literal.
		return p, fmt.Errorf("%s: schedtest:%s must be a statement of its own", r.fs.Position(pos), p.kind)
	}
	list := *p.lists[len(p.lists)-1]
	if len(list) > 0 {
		switch list[0].(type) {
		case *ast.CaseClause, *ast.CommClause:
			// Before the first clause of a switch or select.
			return p, fmt.Errorf("%s: schedtest:%s must be a statement of its own", r.fs.Position(pos), p.kind)
		}
	}
	for _, stmt := range list {
		if stmt.Pos() < pos && pos < stmt.End() {
			return p, fmt.Errorf("%s: schedtest:%s must be a statement of its own", r.fs.Position(pos), p.kind)
		}
	}
	return p, r.follow(&p, cm)
}

// lockMethod returns the name of the method that sel selects when it
// locks or unlocks a mutex or waits on a sync.Cond, and otherwise an
// empty string. A type of the program counts as a mutex when it can be
// locked like a sync.Locker.
func (c *Rewriter) lockMethod(sel *ast.SelectorExpr) string {
	var partner string
	name := sel.Sel.Name
	switch name {
	case "Lock":
		partner = "Unlock"
	case "RLock":
		partner = "RUnlock"
	case "Unlock", "TryLock":
		partner = "Lock"
	case "RUnlock", "TryRLock":
		partner = "RLock"
	case "Wait":
	default:
		return ""
	}
	s := c.info.Selections[sel]
	if s == nil {
		return ""
	}
	t := s.Recv()
	for f := range embedded(s) {
		t = f.Type()
	}
	if ptr, ok := types.Unalias(t).(*types.Pointer); ok {
		t = ptr.Elem()
	}
	switch syncType(t) {
	case "sync.Mutex", "sync.RWMutex", "sync.Locker", "sync.Cond":
		return name
	}
	if partner == "" || !lockSignature(s.Obj()) {
		return ""
	}
	if other, _, _ := types.LookupFieldOrMethod(t, true, s.Obj().Pkg(), partner); other == nil || !lockSignature(other) {
		return ""
	}
	return name
}

// TakesLock reports whether method is Lock, RLock, TryLock or TryRLock of a
// type recv that can be locked like a sync.Mutex. A lock that such a method
// takes belongs to its caller.
func TakesLock(recv types.Type, method types.Object) bool {
	partner := "Unlock"
	switch method.Name() {
	case "RLock", "TryRLock":
		partner = "RUnlock"
	case "Lock", "TryLock":
	default:
		return false
	}
	other, _, _ := types.LookupFieldOrMethod(recv, true, method.Pkg(), partner)
	return lockSignature(method) && other != nil && lockSignature(other)
}

// embedded yields the embedded fields that s passes through and its
// selector leaves out.
func embedded(s *types.Selection) iter.Seq[*types.Var] {
	return func(yield func(*types.Var) bool) {
		t := s.Recv()
		for _, i := range s.Index()[:len(s.Index())-1] {
			if ptr, ok := t.Underlying().(*types.Pointer); ok {
				t = ptr.Elem()
			}
			f := t.Underlying().(*types.Struct).Field(i)
			if !yield(f) {
				return
			}
			t = f.Type()
		}
	}
}

// lockSignature reports whether obj is a method without parameters that
// returns nothing, or only a bool when its name starts with Try.
func lockSignature(obj types.Object) bool {
	fn, ok := obj.(*types.Func)
	if !ok || fn.Signature().Params().Len() > 0 {
		return false
	}
	results := fn.Signature().Results()
	if !strings.HasPrefix(fn.Name(), "Try") {
		return results.Len() == 0
	}
	return results.Len() == 1 && types.Identical(results.At(0).Type(), types.Typ[types.Bool])
}

// substitute replaces the receiver of an invariant in the expression recv.
func (s scope) substitute(recv string) string {
	if s.recv == "" {
		return recv
	}
	x, err := parser.ParseExpr(recv)
	if err != nil {
		return recv
	}
	var spots []int
	for id := range names(x) {
		if id.Name == s.recv {
			spots = append(spots, int(id.Pos())-1)
		}
	}
	for _, at := range slices.Backward(spots) {
		recv = recv[:at] + s.recvValue + recv[at+len(s.recv):]
	}
	return recv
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
