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
	first := ""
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
		if first == "" {
			first, terms = tf.Name(), parts
		}
		if !slices.Equal(sorted(parts), sorted(terms)) {
			return "", fmt.Errorf("schedgen: %s is built for %q and %s for %q; one output needs the same build constraint for all files with directives or selected types",
				filepath.Base(first), orAlways(terms), filepath.Base(tf.Name()), orAlways(parts))
		}
	}
	platform, err := s.platform()
	if err != nil {
		return "", err
	}
	used = append(used, platform...)
	if terms, err = required(first, append(terms, used...)); err != nil || len(terms) == 0 {
		return "", err
	}
	return "//go:build " + join(terms, true).String() + "\n\n", nil
}

// oldestGo is the go version of this module, and so the oldest one that can
// build the output.
const oldestGo = "go1.26"

// operands returns the operands of x, or of !x with not, for the operator &&
// with and, or else for ||. It resolves the version tags that hold for every
// build of the output, where go1.21 would select an older language, moves
// negations to the tags, and drops repeated operands. It reports fixed when
// one operand decides the result, as false does for &&.
func operands(x constraint.Expr, not, and bool) (list []constraint.Expr, fixed bool) {
	pair := func(op bool, x, y constraint.Expr) ([]constraint.Expr, bool) {
		list, fixed := operands(x, not, op)
		more, fixed2 := operands(y, not, op)
		for _, x := range more {
			if !slices.ContainsFunc(list, func(y constraint.Expr) bool { return x.String() == y.String() }) {
				list = append(list, x)
			}
		}
		return list, fixed || fixed2
	}
	op := and
	switch x := x.(type) {
	case nil:
		return nil, false
	case *constraint.NotExpr:
		return operands(x.X, !not, and)
	case *constraint.TagExpr:
		if slices.Contains(build.Default.ReleaseTags, x.Tag) && version.Compare(x.Tag, oldestGo) <= 0 {
			return nil, not == and
		}
		if not {
			return []constraint.Expr{&constraint.NotExpr{X: x}}, false
		}
		return []constraint.Expr{x}, false
	case *constraint.AndExpr:
		op = !not
		list, fixed = pair(op, x.X, x.Y)
	case *constraint.OrExpr:
		op = not
		list, fixed = pair(op, x.X, x.Y)
	}
	switch {
	case op == and:
		return list, fixed
	case fixed:
		// The value that decides one operator has no effect on the other.
		return nil, false
	case len(list) == 0:
		return nil, true
	case len(list) == 1:
		return operands(list[0], false, and)
	}
	// Equal constraints get the same spelling in any order.
	slices.SortFunc(list, func(x, y constraint.Expr) int { return strings.Compare(x.String(), y.String()) })
	return []constraint.Expr{join(list, op)}, false
}

// sorted returns the parts of a constraint as text in a fixed order.
func sorted(parts []constraint.Expr) []string {
	var list []string
	for _, part := range parts {
		list = append(list, part.String())
	}
	slices.Sort(list)
	return list
}

// join combines the parts with && or else ||. It returns nil without any.
func join(parts []constraint.Expr, and bool) constraint.Expr {
	var expr constraint.Expr
	for _, part := range parts {
		switch {
		case expr == nil:
			expr = part
		case and:
			expr = &constraint.AndExpr{X: expr, Y: part}
		default:
			expr = &constraint.OrExpr{X: expr, Y: part}
		}
	}
	return expr
}

// use records that the output depends on the file that holds pos.
func (s *source) use(pos token.Pos) {
	if s.used == nil {
		s.used = map[*token.File]bool{}
	}
	s.used[s.fs.File(pos)] = true
}

// useCode records the files of a declaration that the output copies or
// calls and of everything of this package that it names, and the constants
// whose values the output holds.
func (s *source) useCode(n ast.Node) {
	s.use(n.Pos())
	ast.Inspect(n, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok {
			if obj := s.info.Uses[id]; obj != nil && obj.Pkg() == s.pkg {
				s.use(obj.Pos())
			}
		}
		e, ok := n.(ast.Expr)
		if !ok || s.info.Types[e].Value == nil {
			return true
		}
		if _, ok := ast.Unparen(e).(*ast.BasicLit); !ok {
			s.folded = append(s.folded, e)
			s.useOperands(e)
		}
		return false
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
	default:
		return
	}
	if obj.Pkg() != s.pkg {
		// The output replaces synchronization primitives with controlled
		// values, so it never copies the primitive's layout.
		if syncType(t) == "" || obj.IsAlias() {
			s.useForeign(obj)
		}
		return
	}
	s.use(obj.Pos())
	// The output holds the lengths of arrays as numbers.
	if decl, ok := s.declaration(obj).(*ast.TypeSpec); ok {
		// A definition or alias can inherit its layout from another
		// declaration. Underlying would skip intermediate files.
		s.useType(s.info.TypeOf(decl.Type))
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
	walkValue(t, func(t types.Type) bool {
		s.useType(t)
		return true
	})
}

// declaration returns the part of the source declaring a package object,
// or nil for one declared inside a function.
func (s *source) declaration(obj types.Object) ast.Node {
	for _, file := range s.files {
		if !s.generated[file] {
			if decl := declaration(file, obj); decl != nil {
				return decl
			}
		}
	}
	return nil
}

// declaration returns the part of the file that declares obj outside a
// function, or nil. That is the whole group for a constant that repeats the
// expression of another.
func declaration(file *ast.File, obj types.Object) ast.Node {
	for _, d := range file.Decls {
		if fn, ok := d.(*ast.FuncDecl); ok && fn.Name.Pos() == obj.Pos() {
			// A folded expression can use the result type but never
			// executes the function.
			return fn.Type
		}
		d, ok := d.(*ast.GenDecl)
		if !ok || obj.Pos() < d.Pos() || d.End() <= obj.Pos() {
			continue
		}
		for _, spec := range d.Specs {
			if spec.Pos() <= obj.Pos() && obj.Pos() < spec.End() {
				if v, ok := spec.(*ast.ValueSpec); ok && d.Tok == token.CONST && len(v.Values) == 0 {
					return d
				}
				return spec
			}
		}
	}
	return nil
}

// orAlways describes the builds that satisfy every part.
func orAlways(parts []constraint.Expr) string {
	if len(parts) == 0 {
		return "every build"
	}
	return join(parts, true).String()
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
// without one in its // +build lines, the operating system and architecture
// in its name, and cgo for a file that imports "C", without repeated and
// always true ones. The file needs all of them.
func fileConstraint(name string, file *ast.File) ([]constraint.Expr, error) {
	var parts []constraint.Expr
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
		parts = append(parts, expr)
	}
	for _, spec := range file.Imports {
		if spec.Path.Value == `"C"` {
			parts = append(parts, &constraint.TagExpr{Tag: "cgo"})
		}
	}
	return required(name, parts)
}

// required simplifies a conjunction. An explicit input file can be
// excluded even on the oldest supported Go release. In that case an
// empty list would wrongly make the generated code unconditional.
func required(name string, parts []constraint.Expr) ([]constraint.Expr, error) {
	terms, excluded := operands(join(parts, true), false, true)
	if excluded {
		return nil, fmt.Errorf("%s: build constraint %q excludes all supported Go versions", name, join(parts, true))
	}
	return terms, nil
}

// nameTags returns the tags that a file name such as queue_linux_arm64.go
// implies. The go/build package knows the names but does not export them,
// so ask it whether a file with that suffix belongs to a made-up platform.
func nameTags(base string) []string {
	base, _, _ = strings.Cut(base, ".")
	_, suffix, ok := strings.Cut(base, "_")
	if !ok {
		return nil
	}
	name := "x_" + suffix + ".go"
	ctx := build.Context{GOOS: "none", GOARCH: "none", Compiler: "gc", OpenFile: func(string) (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader("package p\n")), nil
	}}
	if ok, _ := ctx.MatchFile("", name); ok {
		return nil
	}
	// Both GOOS and GOARCH are tags. Only a real OS_arch suffix
	// needs a second tag to make the file match.
	parts := strings.Split(strings.TrimSuffix(suffix, "_test"), "_")
	n := len(parts)
	ctx.BuildTags = parts[n-1:]
	if ok, _ := ctx.MatchFile("", name); !ok && n >= 2 {
		return parts[n-2:]
	}
	return parts[n-1:]
}
