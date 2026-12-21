package compiler

import (
	"fmt"
	"go/ast"
	"go/build"
	"go/build/constraint"
	"go/token"
	"go/types"
	"go/version"
	"io"
	"path/filepath"
	"slices"
	"strings"

	"github.com/loov/schedtest/internal/gosource"
)

// constraint returns the //go:build line for the output. The output uses
// the declarations that the directives and options select, so it must be
// absent from the builds that leave them out. One output cannot serve
// selecting files with different constraints. The files that hold the
// selected code only narrow the constraint, since another build can take
// the same declarations from other files.
func (s *source) constraint() (string, error) {
	first, shared := "", ""
	var terms, used []constraint.Expr
	for _, file := range s.files {
		tf := s.fs.File(file.Package)
		selects := s.selects(file)
		if s.generated[file] || !selects && !s.used[tf] {
			continue
		}
		parts, err := fileConstraint(tf.Name(), file)
		if err != nil {
			return "", err
		}
		if !selects {
			used = append(used, parts...)
			continue
		}
		expr := join(parts)
		if first == "" {
			first, shared, terms = tf.Name(), expr, parts
		}
		if expr != shared {
			return "", fmt.Errorf("schedgen: %s is built for %q and %s for %q; one output needs the same build constraint for all files with directives or selected types",
				filepath.Base(first), orAlways(shared), filepath.Base(tf.Name()), orAlways(expr))
		}
	}
	for _, part := range used {
		same := func(x constraint.Expr) bool { return x.String() == part.String() }
		if tag, ok := part.(*constraint.TagExpr); ok && version.IsValid(tag.Tag) && version.Compare(tag.Tag, oldestGo) <= 0 {
			// Always true. In the output it would select an older language.
			continue
		}
		if !slices.ContainsFunc(terms, same) {
			terms = append(terms, part)
		}
	}
	if len(terms) == 0 {
		return "", nil
	}
	return "//go:build " + join(terms) + "\n\n", nil
}

// oldestGo is the go version of this module, and so the oldest one that can
// build the output.
const oldestGo = "go1.26"

// join returns the constraint that needs every part, or an empty string
// without any.
func join(parts []constraint.Expr) string {
	if len(parts) == 0 {
		return ""
	}
	expr := parts[0]
	for _, part := range parts[1:] {
		expr = &constraint.AndExpr{X: expr, Y: part}
	}
	return expr.String()
}

// use records that the output depends on the file that holds pos.
func (s *source) use(pos token.Pos) {
	if s.used == nil {
		s.used = map[*token.File]bool{}
	}
	s.used[s.fs.File(pos)] = true
}

// useCode records the files of a declaration that the output copies or
// calls and of everything of this package that it names. Generated code
// holds the values of constants, so those of their operands count too.
func (s *source) useCode(n ast.Node) {
	s.use(n.Pos())
	ast.Inspect(n, func(n ast.Node) bool {
		id, ok := n.(*ast.Ident)
		if !ok {
			return true
		}
		obj := s.info.Uses[id]
		if obj == nil || obj.Pkg() != s.pkg {
			return true
		}
		s.use(obj.Pos())
		if c, ok := obj.(*types.Const); ok && !s.constants[c] {
			if s.constants == nil {
				s.constants = map[*types.Const]bool{}
			}
			s.constants[c] = true
			if decl := s.declaration(c); decl != nil {
				s.useCode(decl)
			}
		}
		return true
	})
}

// useType records the files that a type spelled in the output depends on.
// It leaves out the types of fields, since the output need not use each.
func (s *source) useType(t types.Type) {
	var obj *types.TypeName
	switch t := t.(type) {
	case *types.Named:
		obj = t.Obj()
	case *types.Alias:
		obj = t.Obj()
		defer s.useType(types.Unalias(t))
	default:
		return
	}
	if obj.Pkg() != s.pkg {
		return
	}
	s.use(obj.Pos())
	// The output holds the lengths of arrays as numbers.
	if decl := s.declaration(obj); decl != nil {
		ast.Inspect(decl, func(n ast.Node) bool {
			if a, ok := n.(*ast.ArrayType); ok && a.Len != nil {
				s.useCode(a.Len)
			}
			return true
		})
	}
}

// useLayout is useType for a type whose fields and elements the output
// copies as well.
func (s *source) useLayout(t types.Type) {
	s.useType(t)
	switch u := t.Underlying().(type) {
	case *types.Array:
		s.useLayout(u.Elem())
	case *types.Struct:
		for f := range u.Fields() {
			s.useLayout(f.Type())
		}
	}
}

// declaration returns the part of the source that declares a constant or
// type of the package, or nil for one declared inside a function. That is
// the whole group for a constant that repeats the expression of another.
func (s *source) declaration(obj types.Object) ast.Node {
	for _, file := range s.files {
		if s.generated[file] || obj.Pos() < file.FileStart || file.FileEnd <= obj.Pos() {
			continue
		}
		for _, d := range file.Decls {
			d, ok := d.(*ast.GenDecl)
			if !ok || obj.Pos() < d.Pos() || d.End() <= obj.Pos() {
				continue
			}
			for _, spec := range d.Specs {
				if spec.Pos() <= obj.Pos() && obj.Pos() < spec.End() {
					if v, ok := spec.(*ast.ValueSpec); ok && len(v.Values) == 0 {
						return d
					}
					return spec
				}
			}
		}
	}
	return nil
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

// fileConstraint returns the conditions in the //go:build line of a file, or
// without one in its // +build lines, and the operating system and
// architecture in its name. The file needs all of them.
func fileConstraint(name string, file *ast.File) ([]constraint.Expr, error) {
	var parts []constraint.Expr
	var split func(x constraint.Expr)
	split = func(x constraint.Expr) {
		if and, ok := x.(*constraint.AndExpr); ok {
			split(and.X)
			split(and.Y)
			return
		}
		parts = append(parts, x)
	}
	for _, tag := range nameTags(filepath.Base(name)) {
		parts = append(parts, &constraint.TagExpr{Tag: tag})
	}
	var lines, plus []string
	for _, group := range file.Comments {
		for _, c := range group.List {
			switch {
			case c.Pos() > file.Package:
			case constraint.IsGoBuild(c.Text):
				lines = append(lines, c.Text)
			case constraint.IsPlusBuild(c.Text) && group != file.Doc:
				// Go ignores the line without a blank line after it.
				plus = append(plus, c.Text)
			}
		}
	}
	if len(lines) == 0 {
		lines = plus
	}
	for _, line := range lines {
		expr, err := constraint.Parse(line)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		split(expr)
	}
	return parts, nil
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
