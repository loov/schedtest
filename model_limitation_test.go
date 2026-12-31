package schedtest

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"math"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/loov/schedtest/internal/gosource"
	"github.com/loov/schedtest/internal/modelruntime"
	"github.com/loov/schedtest/internal/search"
)

// faults lists the messages that the model may pass to panic as
// plain strings. Such a panic ends the path as a Fault that no deferred
// function can recover, so it fits only an error that is fatal in Go or
// a scenario that breaks a rule of schedtest.
var faults = map[string]string{
	"go of nil func value":               "fatal in Go",
	"mutex already locked":               "deadlock in setup",
	"blocked ":                           "deadlock in setup",
	"blocked channel operation in setup": "deadlock in setup",
	"unsafe.Slice length %d runs past the end of the allocation": "undefined in Go",
	"after setup: ":                            "a type invariant fails before the first step",
	"write to global receiver":                 "the model shares the value between runs",
	"read of Scratch word %d before overwrite": "breaks the Scratch declaration",
	"reference mismatch after setup: ":         "the two runners disagree",
}

// setupFiles only panic while compiling a scenario, during its setup or
// in a diagnostic replay, where nothing recovers and every panic comes
// back as an error. They need no entries in faults.
var setupFiles = map[string]bool{
	"model.go": true, "model_case.go": true, "model_compile.go": true, "model_history.go": true,
	"model_infer.go": true, "model_lanes.go": true, "model_scratch.go": true,
}

// TestPanicClassification checks that every message the model
// panics with has one of the types recoverFailure tells apart, or is
// listed in faults. A new one needs a decision: runtimeError or
// libraryPanic when Go lets a deferred function recover it, Limitation
// when the model falls short, misuse for invalid API calls, fatalUnlock
// for an unlock that would kill native replay, and an entry in faults
// otherwise. A plain panic that describes a gap in the model would come
// back as a Fault, which blames the scenario.
func TestPanicClassification(t *testing.T) {
	meta, err := gosource.List(".")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	var files []*ast.File
	for _, name := range meta.GoFiles {
		f, err := parser.ParseFile(fset, name, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, f)
	}
	info := &types.Info{Uses: map[*ast.Ident]types.Object{}, Types: map[ast.Expr]types.TypeAndValue{}}
	cfg := types.Config{Importer: gosource.Importer(meta.Dir, fset, files)}
	pkg, err := cfg.Check(meta.ImportPath, fset, files, info)
	if err != nil {
		t.Fatal(err)
	}
	// Check the actual conversion types. Their spellings depend on the
	// import name, and a local declaration can shadow a type.
	packages := map[string]*types.Package{pkg.Path(): pkg}
	for _, imp := range pkg.Imports() {
		packages[imp.Path()] = imp
	}
	known := make(map[types.Type]bool)
	for _, typ := range []reflect.Type{
		reflect.TypeFor[plainPanic](), reflect.TypeFor[libraryPanic](), reflect.TypeFor[fatalUnlock](),
		reflect.TypeFor[modelruntime.Limitation](), reflect.TypeFor[search.RuntimeError](),
		reflect.TypeFor[search.ContractViolation](), reflect.TypeFor[search.Misuse](),
	} {
		owner := packages[typ.PkgPath()]
		if owner == nil {
			t.Fatalf("missing package %q for %v", typ.PkgPath(), typ)
		}
		obj, ok := owner.Scope().Lookup(typ.Name()).(*types.TypeName)
		if !ok {
			t.Fatalf("missing panic type %v in %s", typ, owner.Path())
		}
		known[types.Unalias(obj.Type())] = true
	}
	limits := regexp.MustCompile(`(?i)supported|limit|exceed`)
	used := map[string]bool{}
	for i, f := range files {
		file := meta.GoFiles[i]
		if !strings.HasPrefix(file, "model") {
			continue
		}
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			id, _ := ast.Unparen(call.Fun).(*ast.Ident)
			if info.Uses[id] != types.Universe.Lookup("panic") {
				return true
			}
			if wrap, ok := ast.Unparen(call.Args[0]).(*ast.CallExpr); ok {
				if tv := info.Types[wrap.Fun]; tv.IsType() && known[types.Unalias(tv.Type)] {
					return true
				}
			}
			var text string
			ast.Inspect(call.Args[0], func(n ast.Node) bool {
				if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
					if text == "" {
						text, _ = strconv.Unquote(lit.Value)
					}
					if limits.MatchString(lit.Value) {
						t.Errorf("%s: panic(%s) describes a model limit; wrap it in limitation", fset.Position(lit.Pos()), lit.Value)
					}
				}
				return true
			})
			if text == "" || setupFiles[file] {
				return true // passes on a value with its own type
			}
			used[text] = true
			if faults[text] == "" {
				t.Errorf("%s: classify panic(%q), see faults", fset.Position(call.Pos()), text)
			}
			return true
		})
	}
	for text := range faults {
		if !used[text] {
			t.Errorf("no panic(%q) left, remove it from faults", text)
		}
	}
}

// TestLimitedFailure checks that checkError classifies by the flag limit
// sets, not by the text. A scenario panic in a frameless actor labelled
// "model" starts with "model: " too.
func TestLimitedFailure(t *testing.T) {
	var s image
	s.failure = "model: boom"
	if _, ok := s.checkError().(Fault); !ok {
		t.Errorf("scenario panic %q: got %#v, want Fault", s.failure, s.checkError())
	}
	s.limit("call depth exceeds 128 frames")
	if _, ok := s.checkError().(Limitation); !ok {
		t.Errorf("limit: got %#v, want Limitation", s.checkError())
	}
}

// TestStateID checks the boundary shared by indexed and full snapshots
// without having to allocate several billion states.
func TestStateID(t *testing.T) {
	if strconv.IntSize == 32 {
		t.Skip("an int counts no more states than an ID")
	}
	full := uint64(math.MaxUint32) + 1
	if id := stateID(int(full - 1)); id != math.MaxUint32 {
		t.Fatalf("last ID = %d", id)
	}
	defer func() {
		if e := recover(); e != modelruntime.Limitation("too many model states") {
			t.Fatalf("expected state limit, got %v", e)
		}
	}()
	stateID(int(full))
}

// TestIDLimit checks that running out of state IDs reports a limitation.
// The search saves states outside the actor's own recovery.
func TestIDLimit(t *testing.T) {
	if strconv.IntSize == 32 {
		t.Skip("an int counts no more states than an ID")
	}
	m, err := Compile(func(s *Scenario) { s.Go("", func(a *Actor) { a.Step("x") }) })
	if err != nil {
		t.Fatal(err)
	}
	full := uint64(math.MaxUint32) + 1
	resume := m.Resume
	m.Resume = func(state ModelState, c Choice) ModelState {
		managed(m).states.count = int(full)
		return resume(state, c)
	}
	_, err = m.Explore(Options{})
	if !errors.As(err, new(Limitation)) || !strings.Contains(err.Error(), "too many model states") {
		t.Fatalf("want a limitation, got %#v", err)
	}
}
