package compiler

import (
	"fmt"
	"go/ast"
	"go/build"
	"go/build/constraint"
	"go/token"
	"io"
	"path/filepath"
	"slices"
	"strings"

	"github.com/loov/schedtest/internal/gosource"
)

// constraint returns the //go:build line for the output. The output uses
// the declarations that the directives and options select, so it must be
// absent from the builds that leave them out. One output cannot serve files
// with different constraints.
func (s *source) constraint() (string, error) {
	first, shared := "", ""
	for _, file := range s.files {
		if s.generated[file] || !s.selects(file) {
			continue
		}
		name := s.fs.Position(file.Package).Filename
		expr, err := fileConstraint(name, file)
		if err != nil {
			return "", err
		}
		if first == "" {
			first, shared = name, expr
		}
		if expr != shared {
			return "", fmt.Errorf("schedgen: %s is built for %q and %s for %q; one output needs the same build constraint for all files with directives or selected types",
				filepath.Base(first), orAlways(shared), filepath.Base(name), orAlways(expr))
		}
	}
	if shared == "" {
		return "", nil
	}
	return "//go:build " + shared + "\n\n", nil
}

func orAlways(expr string) string {
	if expr == "" {
		return "every build"
	}
	return expr
}

// selects reports whether the file holds a generator directive, or with
// State and Native a type they name.
func (s *source) selects(file *ast.File) bool {
	if s.State == "" && s.Native == "" {
		return slices.ContainsFunc(file.Comments, func(group *ast.CommentGroup) bool {
			return slices.ContainsFunc(group.List, func(c *ast.Comment) bool {
				tag, _, _ := gosource.Directive(c.Text)
				return tag == "actor" || tag == "atomic" || tag == "scenario" || tag == "state"
			})
		})
	}
	for _, d := range file.Decls {
		if d, ok := d.(*ast.GenDecl); ok && d.Tok == token.TYPE {
			for _, spec := range d.Specs {
				if name := spec.(*ast.TypeSpec).Name.Name; name == s.Native || slices.Contains(s.states, name) {
					return true
				}
			}
		}
	}
	return false
}

// fileConstraint combines the //go:build line of a file with the operating
// system and architecture in its name.
func fileConstraint(name string, file *ast.File) (string, error) {
	var parts []constraint.Expr
	for _, tag := range nameTags(filepath.Base(name)) {
		parts = append(parts, &constraint.TagExpr{Tag: tag})
	}
	for _, group := range file.Comments {
		for _, c := range group.List {
			if c.Pos() < file.Package && constraint.IsGoBuild(c.Text) {
				expr, err := constraint.Parse(c.Text)
				if err != nil {
					return "", fmt.Errorf("%s: %w", name, err)
				}
				parts = append(parts, expr)
			}
		}
	}
	if len(parts) == 0 {
		return "", nil
	}
	expr := parts[0]
	for _, part := range parts[1:] {
		expr = &constraint.AndExpr{X: expr, Y: part}
	}
	return expr.String(), nil
}

// nameTags returns the tags that a file name such as queue_linux_arm64.go
// implies. The go/build package knows the names but does not export them,
// so ask it whether a file with that suffix belongs to a made-up platform.
func nameTags(base string) []string {
	matches := func(suffix, goos, goarch string) bool {
		ctx := build.Context{GOOS: goos, GOARCH: goarch, Compiler: "gc", OpenFile: func(string) (io.ReadCloser, error) {
			return io.NopCloser(strings.NewReader("package p\n")), nil
		}}
		ok, err := ctx.MatchFile("", "x_"+suffix+".go")
		return err == nil && ok
	}
	isOS := func(tag string) bool { return !matches(tag, "none", "none") && matches(tag, tag, "none") }
	isArch := func(tag string) bool { return !matches(tag, "none", "none") && matches(tag, "none", tag) }
	base, _, _ = strings.Cut(base, ".")
	parts := strings.Split(strings.TrimSuffix(base, "_test"), "_")[1:]
	switch n := len(parts); {
	case n >= 2 && isOS(parts[n-2]) && isArch(parts[n-1]):
		return parts[n-2:]
	case n >= 1 && (isOS(parts[n-1]) || isArch(parts[n-1])):
		return parts[n-1:]
	}
	return nil
}
