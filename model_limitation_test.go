package schedtest

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"math"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// faults lists the messages that the interpreter may pass to panic as
// plain strings. Such a panic ends the path as a Fault that no deferred
// function can recover, so it fits only an error that is fatal in Go or
// a scenario that breaks a rule of schedtest.
var faults = map[string]string{
	"sync: unlock of unlocked mutex":                             "fatal in Go",
	"sync: Unlock of unlocked RWMutex":                           "fatal in Go",
	"sync: RUnlock of unlocked RWMutex":                          "fatal in Go",
	"go of nil func value":                                       "fatal in Go",
	"mutex already locked":                                       "deadlock in setup",
	"blocked ":                                                   "deadlock in setup",
	"blocked channel operation in setup":                         "deadlock in setup",
	"unsafe.Slice length %d runs past the end of the allocation": "undefined in Go",
	"use the history passed to CompileLinear":                    "misuse of the scenario API",
	"invalid history index":                                      "misuse of the scenario API",
	"history fields must be exported":                            "misuse of the scenario API",
	"an invariant has no current actor to ask Held about":        "misuse of Held",
	"an invariant has no current actor to ask RHeld about":       "misuse of RHeld",
	"after setup: ":                                              "a type invariant fails before the first step",
	"scheduling point in contract: ":                             "contracts must not block",
	"scheduling point outside actor: ":                           "setup and checks must not block",
	"condition operation in read-only check":                     "checks must not write",
	"pool operation in ":                                         "checks must not write",
	"cancel in ":                                                 "checks must not write",
	"timer in ":                                                  "checks must not write",
	"context.AfterFunc in ":                                      "checks must not write",
	"context.AfterFunc stop in ":                                 "checks must not write",
	"registration in ":                                           "checks must not write",
	"go in ":                                                     "checks must not write",
	"heap allocation in invariant":                               "checks must not write",
	" changed shared state":                                      "checks must not write",
	"write to global receiver":                                   "the model shares the value between runs",
	"read of Scratch word %d before overwrite":                   "breaks the Scratch declaration",
	"runtime.Goexit outside an actor":                            "misuse of the scenario API",
	"register actors during setup":                               "misuse of the scenario API",
	"invalid group size":                                         "misuse of the scenario API",
	"nil actor":                                                  "misuse of the scenario API",
	"nil condition variable":                                     "misuse of the scenario API",
	"invalid Can probe":                                          "misuse of the scenario API",
	"register a transition check during setup":                   "misuse of the scenario API",
	"register a named predicate during setup":                    "misuse of the scenario API",
	"duplicate predicate ":                                       "misuse of the scenario API",
	"register response conditions during setup":                  "misuse of the scenario API",
	"register one eventual condition during setup":               "misuse of the scenario API",
	"register invariants during setup":                           "misuse of the scenario API",
	"invalid choice count":                                       "misuse of the scenario API",
	"scenario registered no actors":                              "misuse of the scenario API",
	"reference mismatch after setup: ":                           "the two runners disagree",
}

// setupFiles only panic while compiling a scenario, during its setup or
// in a diagnostic replay, where nothing recovers and every panic comes
// back as an error. They need no entries in faults.
var setupFiles = map[string]bool{
	"model.go": true, "model_case.go": true, "model_compile.go": true, "model_generate.go": true, "model_history.go": true,
	"model_infer.go": true, "model_lanes.go": true, "model_scratch.go": true,
}

// TestPanicClassification checks that every message the interpreter
// panics with has one of the types recoverFailure tells apart, or is
// listed in faults. A new one needs a decision: runtimeError or
// libraryPanic when Go lets a deferred function recover it, limitation
// when the model falls short, and an entry in faults otherwise. A plain
// panic that describes a gap in the model would come back as a Fault,
// which blames the scenario.
func TestPanicClassification(t *testing.T) {
	files, err := filepath.Glob("model*.go")
	if err != nil {
		t.Fatal(err)
	}
	limits := regexp.MustCompile(`(?i)supported|limit|exceed`)
	used := map[string]bool{}
	fset := token.NewFileSet()
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || !isIdent(call.Fun, "panic") {
				return true
			}
			if wrap, ok := call.Args[0].(*ast.CallExpr); ok {
				for _, kind := range []string{"limitation", "runtimeError", "libraryPanic", "contractViolation"} {
					if isIdent(wrap.Fun, kind) {
						return true
					}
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
	for name, op := range intrinsics {
		text, _, _ := strings.Cut(op.refusal, "%s")
		used[text] = true
		if text != "" && (faults[text] == "" || limits.MatchString(text)) {
			t.Errorf("%s: classify the refusal %q, see faults", name, op.refusal)
		}
	}
	for text := range faults {
		if !used[text] {
			t.Errorf("no panic(%q) left, remove it from faults", text)
		}
	}
}

func isIdent(x ast.Expr, name string) bool {
	id, ok := x.(*ast.Ident)
	return ok && id.Name == name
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
		if e := recover(); e != limitation("too many model states") {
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
		m.model.states.count = int(full)
		return resume(state, c)
	}
	_, err = m.Explore(Options{})
	if !errors.As(err, new(Limitation)) || !strings.Contains(err.Error(), "too many model states") {
		t.Fatalf("want a limitation, got %#v", err)
	}
}
