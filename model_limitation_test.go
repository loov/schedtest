package schedtest

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestLimitationPanics checks that interpreter panics describing Go
// behavior the model does not support, or one of its limits, use
// limitation. A plain panic would come back as a Fault, which blames the
// scenario for a gap in schedtest.
func TestLimitationPanics(t *testing.T) {
	files, err := filepath.Glob("model*.go")
	if err != nil {
		t.Fatal(err)
	}
	words := regexp.MustCompile(`(?i)supported|limit|exceed`)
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
			if !ok || !isIdent(call.Fun, "panic") || len(call.Args) != 1 {
				return true
			}
			if wrap, ok := call.Args[0].(*ast.CallExpr); ok && isIdent(wrap.Fun, "limitation") {
				return true
			}
			ast.Inspect(call.Args[0], func(n ast.Node) bool {
				if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING && words.MatchString(lit.Value) {
					t.Errorf("%s: panic(%s) describes a model limit; wrap it in limitation", fset.Position(lit.Pos()), lit.Value)
				}
				return true
			})
			return true
		})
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
