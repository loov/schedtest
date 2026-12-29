package compiler

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/loov/schedtest/internal/gosource"
)

// writeOverlay writes an overlay file unless there is nothing to replace.
func writeOverlay(path string, replace map[string]string) (string, error) {
	if len(replace) == 0 {
		return "", nil
	}
	data, err := json.Marshal(struct{ Replace map[string]string }{replace})
	if err != nil {
		return "", err
	}
	return path, os.WriteFile(path, data, 0600)
}

// plansBeside returns the path of a test file that pkg does not have, for
// plans that go beside the DefaultOutput.
func plansBeside(pkg gosource.Package) string {
	files := slices.Concat(pkg.GoFiles, pkg.TestGoFiles, pkg.XTestGoFiles, pkg.IgnoredGoFiles)
	name := "schedtest_plans_test.go"
	for i := 2; ; i++ {
		path := filepath.Join(pkg.Dir, name)
		if _, err := os.Lstat(path); os.IsNotExist(err) && !slices.Contains(files, name) {
			return path
		}
		name = fmt.Sprintf("schedtest_plans%d_test.go", i)
	}
}

// stage writes a temporary test file and maps its destination in the build
// overlay. Each destination can have only one replacement.
func stage(dir, dst string, code []byte, replace map[string]string) error {
	if _, ok := replace[dst]; ok {
		return fmt.Errorf("schedtest: %s staged twice in the test overlay", dst)
	}
	f, err := os.CreateTemp(dir, "package*_test.go")
	if err != nil {
		return err
	}
	_, err = f.Write(code)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	replace[dst] = f.Name()
	return nil
}

// A generated encoder starts with pointers to the world and State.
// A native wrapper starts with pointers to Actor and the receiver.
// Both are ordinary functions. Plans also declare frames or register
// themselves at package initialization.
func helpersOnly(data []byte) bool {
	file, err := parser.ParseFile(token.NewFileSet(), "", data, parser.SkipObjectResolution)
	if err != nil {
		return false
	}
	found := false
	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.GenDecl:
			if d.Tok != token.IMPORT {
				return false
			}
		case *ast.FuncDecl:
			params := d.Type.Params.List
			if d.Recv != nil || d.Type.TypeParams != nil || d.Body == nil || len(params) < 2 {
				return false
			}
			for _, param := range params[:2] {
				if _, ok := param.Type.(*ast.StarExpr); !ok {
					return false
				}
			}
			found = true
		default:
			return false
		}
	}
	return found
}

// parseDirectives parses a source file and checks its directives. It
// returns nil for a file without any, and for a file with a syntax error,
// which go test reports with the rest of the build.
func parseDirectives(name string, data []byte) (*token.FileSet, *ast.File) {
	if !bytes.Contains(data, []byte("schedtest:")) {
		return nil, nil
	}
	fs := token.NewFileSet()
	file, err := parser.ParseFile(fs, name, data, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return nil, nil
	}
	return fs, file
}

// directives checks every //schedtest: comment in a file and reports
// whether one asks for actors or plans, whether one asks for a state
// encoder and whether the file wants native wrappers. The overlay, Generate
// and Explain all use it, so none of them ignores a directive that another
// rejects. Examples inside string literals do not count.
func directives(fs *token.FileSet, file *ast.File) (plans, state, native bool, err error) {
	if err := gosource.CheckDirectives(fs, file); err != nil {
		return false, false, false, err
	}
	// place maps the comments in declaration docs to the directives that
	// have an effect there.
	place := map[*ast.Comment][]string{}
	attach := func(doc *ast.CommentGroup, tags ...string) {
		if doc != nil {
			for _, c := range doc.List {
				place[c] = tags
			}
		}
	}
	for _, d := range file.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			tags := []string{"actor", "scenario"}
			if d.Recv != nil {
				tags = append(tags, "atomic")
			}
			if marked(d.Doc, "scenario") {
				tags = append(tags, "queued")
			}
			attach(d.Doc, tags...)
		case *ast.GenDecl:
			if d.Tok == token.TYPE {
				attach(d.Doc, "state")
				for _, spec := range d.Specs {
					attach(spec.(*ast.TypeSpec).Doc, "state")
				}
			}
		}
	}
	for _, group := range file.Comments {
		for _, c := range group.List {
			name, args, ok := gosource.Directive(c.Text)
			if !ok {
				continue
			}
			fail := func(msg string) (bool, bool, bool, error) {
				return false, false, false, fmt.Errorf("%v: //schedtest:%s %s", fs.Position(c.Pos()), name, msg)
			}
			switch name {
			case "native":
				if args != "" {
					return fail("takes no arguments")
				}
				if !strings.HasSuffix(fs.File(c.Pos()).Name(), "_test.go") {
					return fail("must be in a test file")
				}
				native = true
			case "scenario", "atomic":
				if args == "" && !slices.Contains(place[c], name) {
					if name == "atomic" {
						return fail("must be in the doc comment of a method")
					}
					return fail("must be in the doc comment of its declaration")
				}
				plans = plans || name == "scenario"
			case "actor", "state", "queued":
				if args != "" {
					return fail("takes no arguments")
				}
				if !slices.Contains(place[c], name) {
					if name == "queued" {
						return fail("must be next to //schedtest:scenario in the doc comment of a function")
					}
					return fail("must be in the doc comment of its declaration")
				}
				if name == "state" {
					state = true
				} else {
					plans = true
				}
			}
		}
	}
	return plans, state, native, nil
}
