package contract

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"go/version"
	"math"
	"strings"

	"golang.org/x/tools/go/ast/astutil"
)

// scope is where the expression of a contract stands.
type scope struct {
	*types.Scope           // the innermost one of the program
	pos          token.Pos // where the names around it are looked up
	// recv is the receiver of an invariant, which exists in no scope of the
	// package checked without contracts. It hides the rest of the package.
	recv *types.Var
	old  bool // old has a meaning, as in an ensures
}

// typed is the expression of a contract with its types.
type typed struct {
	src   string    // without the comment after it
	x     ast.Expr  // src as written, at positions from 1
	start token.Pos // of src in the file
	in    scope

	// checked is x as the type checker saw it. It has x in place of old(x)
	// and a variable in place of the call of a lock state method.
	checked ast.Expr
	info    *types.Info
	uses    map[types.Object]bool       // what the check reads outside old, including lock receivers
	states  map[token.Pos]lockState     // by the closing parenthesis of the call
	results map[token.Pos]bool          // result uses passed by address to an ensures
	entry   map[token.Pos]bool          // identifiers and calls inside old
	olds    map[token.Pos]*ast.CallExpr // likewise, with old in the way
}

// lockState is the stub that stands in for a call of a lock state method and
// whether the lock is a pointer or has an address to take.
type lockState struct {
	stub                 string
	pointer, addressable bool
	recv                 ast.Expr // checked receiver before replace removes it
}

// stateBool and stateInt name the variables that stand in for calls of lock
// state methods. The dollar sign keeps source declarations from hiding them.
const (
	stateBool = "$schedtest_bool"
	stateInt  = "$schedtest_int"
)

// typed finds the types in src at in. The names in a function literal of src
// count too. Each call of a lock state method fails to type-check, since sync
// has no such method, but not before its receiver has a type. A call that is
// one of lockStateStubs then gets a variable of its result type in its place
// for the next attempt.
func (c *Rewriter) typed(parsed ast.Expr, src string, start token.Pos, in scope) (*typed, error) {
	t := &typed{x: parsed, src: src, start: start, in: in, uses: map[types.Object]bool{}, states: map[token.Pos]lockState{}, olds: map[token.Pos]*ast.CallExpr{}}
	hasOld, err := t.oldArguments(c.fs)
	if err != nil {
		return nil, err
	}
	at := c.visible(in)
	// Keep the types from every attempt so old arguments inside a
	// replaced receiver still have their bindings.
	t.info = &types.Info{
		Types:      map[ast.Expr]types.TypeAndValue{},
		Defs:       map[*ast.Ident]types.Object{},
		Implicits:  map[ast.Node]types.Object{},
		Scopes:     map[ast.Node]*types.Scope{},
		Uses:       map[*ast.Ident]types.Object{},
		Selections: map[*ast.SelectorExpr]*types.Selection{},
	}
	for {
		t.checked = parsed
		if hasOld || len(t.states) != 0 {
			// Only a rewrite needs fresh syntax nodes.
			t.checked, _ = parser.ParseExpr(src)
			t.replace()
		}
		err := types.CheckExpr(token.NewFileSet(), c.pkg, at, t.checked, t.info)
		if err == nil {
			// Arguments of old run when the defer is registered. Only their
			// saved values belong in the deferred call. Match positions since
			// retries use fresh syntax nodes.
			if len(t.olds) != 0 {
				t.entry = make(map[token.Pos]bool)
				ast.Inspect(t.x, func(n ast.Node) bool {
					call, ok := n.(*ast.CallExpr)
					if !ok || t.olds[call.Rparen] == nil {
						return true
					}
					// Constants stay in the deferred expression. It still
					// needs names used in expressions such as len(array).
					if t.info.Types[t.olds[call.Rparen].Args[0]].Value != nil {
						return false
					}
					for node := range ast.Preorder(call) {
						switch x := node.(type) {
						case *ast.Ident:
							t.entry[x.Pos()] = true
						case *ast.CallExpr:
							t.entry[x.Rparen] = true
						}
					}
					return false
				})
			}
			for id, obj := range t.info.Uses {
				if !t.entry[id.Pos()] {
					t.uses[obj] = true
					if v, ok := obj.(*types.Var); in.old && ok && v.Kind() == types.ResultVar && v.Parent() == in.Scope {
						if t.results == nil {
							t.results = make(map[token.Pos]bool)
						}
						t.results[id.Pos()] = true
					}
				}
			}
			return t, nil
		}
		if !t.findStates(c.pkg) {
			// The positions of x start at 1, as those of its types do.
			if te, ok := errors.AsType[types.Error](err); ok {
				return t, &typeError{c.fs.Position(start + te.Pos - 1), te.Msg}
			}
			return t, &typeError{c.fs.Position(start), err.Error()}
		}
	}
}

// typeError is an error in the expression of a contract.
type typeError struct {
	pos token.Position
	msg string
}

func (e *typeError) Error() string { return fmt.Sprintf("%s: %s", e.pos, e.msg) }

// visible returns a position where the type checker finds the names that in
// can use. Those of the program are not enough. After the last statement of a
// case clause no position lies in its scope, and the package has neither the
// receiver of an invariant nor the variables that replace uses. So they get a
// scope of their own, past every file.
func (c *Rewriter) visible(in scope) token.Pos {
	c.scopes++
	at := token.Pos(math.MaxInt - c.scopes)
	own := types.NewScope(c.pkg.Scope(), at, at+1, "contract")
	if in.recv != nil {
		own.Insert(in.recv)
	}
	for s := in.Scope; s != nil && s != c.pkg.Scope(); s = s.Parent() {
		for _, name := range s.Names() {
			if _, obj := in.LookupParent(name, in.pos); obj != nil {
				own.Insert(obj)
			}
		}
	}
	own.Insert(types.NewVar(token.NoPos, c.pkg, stateBool, types.Typ[types.Bool]))
	own.Insert(types.NewVar(token.NoPos, c.pkg, stateInt, types.Typ[types.Int]))
	return at
}

// signature returns a position where the type checker finds what the types in
// the signature of a function can name when in is the scope of that function.
// Its parameters and results hide nothing there.
func (c *Rewriter) signature(in scope) token.Pos {
	c.scopes++
	at := token.Pos(math.MaxInt - c.scopes)
	own := types.NewScope(c.pkg.Scope(), at, at+1, "signature")
	for s := in.Scope; s != nil && s != c.pkg.Scope(); s = s.Parent() {
		for _, name := range s.Names() {
			if obj := s.Lookup(name); !isVar(obj) {
				own.Insert(obj) // unless an inner scope declares name
			}
		}
	}
	return at
}

func isVar(obj types.Object) bool {
	_, ok := obj.(*types.Var)
	return ok
}

// replace prepares checked for the type checker, see typed.
func (t *typed) replace() {
	// The inner one of nested calls of old is a name like any other.
	within := 0
	t.checked = astutil.Apply(t.checked, func(cur *astutil.Cursor) bool {
		call, ok := cur.Node().(*ast.CallExpr)
		if !ok {
			return true
		}
		if state, ok := t.states[call.Rparen]; ok {
			name := stateBool
			switch state.stub {
			case "schedtest_Readers", "schedtest_Count", "schedtest_Waiters":
				name = stateInt
			}
			cur.Replace(&ast.Ident{NamePos: call.Pos(), Name: name})
			return false // keep old calls from the checked receiver
		}
		if t.isOld(call) {
			within++
		}
		return true
	}, func(cur *astutil.Cursor) bool {
		if call, ok := cur.Node().(*ast.CallExpr); ok && t.isOld(call) {
			if within--; within == 0 {
				t.olds[call.Rparen] = call
				cur.Replace(&ast.ParenExpr{Lparen: call.Lparen, X: call.Args[0], Rparen: call.Rparen})
			}
		}
		return true
	}).(ast.Expr)
}

// oldArguments reports whether the expression uses old and rejects a call
// without exactly one value.
func (t *typed) oldArguments(fs *token.FileSet) (bool, error) {
	if !t.in.old {
		return false, nil
	}
	found := false
	for n := range ast.Preorder(t.x) {
		if call, ok := n.(*ast.CallExpr); ok {
			if id, ok := call.Fun.(*ast.Ident); ok && id.Name == "old" {
				if len(call.Args) != 1 || call.Ellipsis.IsValid() {
					return false, fmt.Errorf("%s: old takes one value", fs.Position(t.start+call.Pos()-1))
				}
				found = true
			}
		}
	}
	return found, nil
}

// inner returns an identifier in x that stands for something that a function
// literal around x declares, or nil.
func (t *typed) inner(x ast.Expr) *ast.Ident {
	if len(t.info.Defs) == 0 && len(t.info.Implicits) == 0 {
		return nil
	}
	var found *ast.Ident
	// Check all attempts. Replacing a lock-state call removes its receiver
	// from the checked tree, but the original use is still in info.
	for use, obj := range t.info.Uses {
		if use.Pos() < x.Pos() || use.Pos() >= x.End() || found != nil && found.Pos() <= use.Pos() {
			continue
		}
		// Each type switch case has its own implicit variable.
		for clause, decl := range t.info.Implicits {
			if obj == decl && (clause.Pos() < x.Pos() || clause.Pos() >= x.End()) {
				found = use
				break
			}
		}
		for def, decl := range t.info.Defs {
			if obj == decl && (def.Pos() < x.Pos() || def.Pos() >= x.End()) {
				found = use
				break
			}
		}
	}
	return found
}

// isOld reports whether call saves a value on entry to the function.
func (t *typed) isOld(call *ast.CallExpr) bool {
	id, ok := call.Fun.(*ast.Ident)
	return ok && id.Name == "old" && t.in.old && len(call.Args) == 1
}

// findStates adds the calls of lock state methods whose receivers have got
// types to states, and reports whether there was one. A type with a real
// method of that name keeps its call.
func (t *typed) findStates(pkg *types.Package) bool {
	found := false
	ast.Inspect(t.checked, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || len(call.Args) != 0 {
			return true
		}
		tv := t.info.Types[sel.X]
		if tv.Type == nil || !tv.IsValue() {
			return true
		}
		lock := tv.Type
		ptr, pointer := lock.Underlying().(*types.Pointer)
		if pointer {
			lock = ptr.Elem()
		}
		stub := lockStateStubs[[2]string{strings.TrimPrefix(syncType(lock), "sync."), sel.Sel.Name}]
		if method, _, _ := types.LookupFieldOrMethod(tv.Type, true, pkg, sel.Sel.Name); stub == "" || method != nil {
			return true
		}
		t.states[call.Rparen] = lockState{stub, pointer, tv.Addressable(), sel.X}
		found = true
		return true
	})
	return found
}

// oldFunc arranges for the value of x to be saved for one old(x) in a
// contract and returns the name that stands in for the call. code is x with
// its lock state calls replaced, and pos is where x starts in the file.
type oldFunc func(x ast.Expr, src, code string, pos token.Pos) (string, error)

// code turns the expression into Go code. It replaces each old(x) with the
// name that old returns, and each call of a lock state method with its stub.
func (r *fileContracts) code(t *typed, old oldFunc) (string, error) {
	return r.codeOf(t, t.x, old)
}

// codeOf is code for x, a part of the expression.
func (r *fileContracts) codeOf(t *typed, x ast.Expr, old oldFunc) (string, error) {
	from := int(x.Pos()) - 1
	src := t.src[from : x.End()-1]
	file := func(p token.Pos) token.Pos { return t.start + p - 1 }
	var edits []insertion
	var err error
	ast.Inspect(x, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok && t.results[id.Pos()] {
			// Read the actual result so &x and addresses of fields
			// still designate the storage the callee returned.
			edits = append(edits, insertion{int(id.Pos()) - 1 - from, len(id.Name), "(*" + id.Name + ")" + r.at(file(id.End()))})
			return false
		}
		call, ok := n.(*ast.CallExpr)
		if !ok || err != nil {
			return err == nil
		}
		text := t.src[call.Pos()-1 : call.End()-1]
		edit := func(code string) {
			edits = append(edits, insertion{int(call.Pos()) - 1 - from, len(text), code + r.at(file(call.End()))})
		}
		if saved := t.olds[call.Rparen]; saved != nil {
			arg := call.Args[0]
			if id := t.inner(arg); id != nil {
				err = fmt.Errorf("%s: old: %s has no value on entry", r.fs.Position(file(id.Pos())), id.Name)
				return false
			}
			var code, name string
			if code, err = r.codeOf(t, arg, nil); err == nil {
				if name, err = old(saved.Args[0], t.src[arg.Pos()-1:arg.End()-1], code, file(arg.Pos())); err == nil {
					edit(name)
				}
			}
			return false
		}
		state, ok := t.states[call.Rparen]
		if !ok {
			return true
		}
		if v := r.pkg.GoVersion(); v != "" && version.Compare(v, "go1.18") < 0 {
			// The stub is generic.
			err = fmt.Errorf("%s: %s needs go 1.18 or later in go.mod, not %s", r.fs.Position(file(call.Pos())), text, strings.TrimPrefix(v, "go"))
			return false
		}
		sel := call.Fun.(*ast.SelectorExpr)
		if !state.pointer && !state.addressable {
			err = fmt.Errorf("%s: %s reads the mutex in place, and %s has no address", r.fs.Position(file(call.Pos())), sel.Sel.Name, t.src[sel.X.Pos()-1:sel.X.End()-1])
			return false
		}
		if err = r.available(t, state.stub, call.Pos()); err != nil {
			return false
		}
		r.needed[state.stub] = true
		var recv string
		if recv, err = r.codeOf(t, sel.X, old); err == nil {
			if !state.pointer {
				recv = "&(" + recv + ")"
			}
			edit(state.stub + "(" + recv + ")")
		}
		return false
	})
	if err != nil {
		return "", err
	}
	if len(edits) == 0 {
		return src, nil
	}
	return string(splice([]byte(src), edits)), nil
}
