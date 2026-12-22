package gosource

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"regexp"
	"slices"
	"strings"
)

// directives names every //schedtest: directive. The generator reads some
// and the interpreter the others, but both reject a name missing here.
var directives = map[string]bool{
	"actor": true, "atomic": true, "native": true, "queued": true, "scenario": true, "state": true,
	"assert": true, "ensures": true, "invariant": true, "lockorder": true, "requires": true,
}

// Directive splits a //schedtest: comment into its name and arguments. Any
// white space may separate them.
func Directive(comment string) (name, args string, ok bool) {
	rest, ok := strings.CutPrefix(comment, "//schedtest:")
	if !ok {
		return "", "", false
	}
	if i := strings.IndexAny(rest, " \t\r"); i >= 0 {
		return rest[:i], strings.TrimSpace(rest[i:]), true
	}
	return rest, "", true
}

// CheckDirectives rejects comments that look like a directive but that no
// tool would read, because of a misspelled name or a space after the
// slashes. Otherwise the check or actor they ask for would be missing
// without notice. With a space it can also be prose, so that is an error only
// where the directive would have an effect.
func CheckDirectives(fs *token.FileSet, file *ast.File) error {
	for _, group := range file.Comments {
		for _, c := range group.List {
			if name, _, ok := Directive(c.Text); ok && !directives[name] {
				return fmt.Errorf("%s: unknown directive //schedtest:%s, want one of %s",
					fs.Position(c.Pos()), name, strings.Join(slices.Sorted(maps.Keys(directives)), ", "))
			}
			rest, ok := strings.CutPrefix(c.Text, "//")
			if text := strings.TrimLeft(rest, " \t"); ok && text != rest {
				if name, args, ok := Directive("//" + text); ok && directives[name] && applies(file, c, name, args) {
					return fmt.Errorf("%s: write //schedtest:%s without a space after the slashes", fs.Position(c.Pos()), name)
				}
			}
		}
	}
	return nil
}

// ident matches a Go identifier.
const ident = `[\pL_][\pL_\p{Nd}]*`

// methodArg matches Type.Method or Type.field, and actorArg an actor of a
// scenario with its optional count or delay.
var (
	methodArg = regexp.MustCompile(`^` + ident + `\.` + ident + `$`)
	actorArg  = regexp.MustCompile(`^` + ident + `(\.` + ident + `)?(\*\d+|@[\d.a-zµμ]+)?$`)
)

// wellFormed reports whether args is empty or has the syntax of the
// directive called name. A sentence that starts with the name of a directive
// rarely does. Where it does, as in "scenario names actors", it counts as a
// directive, since a missing check is worse than a comment to reword.
func wellFormed(name, args string) bool {
	if args == "" {
		return true
	}
	switch name {
	case "native", "actor", "queued", "state":
		return false
	case "atomic":
		return methodArg.MatchString(args)
	case "scenario":
		words := strings.Fields(args)
		return len(words) > 1 && token.IsIdentifier(words[0]) &&
			!slices.ContainsFunc(words[1:], func(word string) bool { return !actorArg.MatchString(word) })
	case "lockorder":
		args, _, _ = strings.Cut(args, "//")
		words := strings.Fields(args)
		return strings.Contains(args, "<") || len(words) == 3 && words[1] == "by" && methodArg.MatchString(words[0])
	}
	// The others hold a contract.
	_, err := parser.ParseExpr(args)
	return err == nil
}

// applies reports whether a tool would read the directive at c.
func applies(file *ast.File, c *ast.Comment, name, args string) bool {
	if !wellFormed(name, args) {
		return false
	}
	switch name {
	case "native":
		return true
	case "scenario", "atomic":
		if args != "" {
			return true
		}
	}
	in := func(doc *ast.CommentGroup) bool { return doc != nil && slices.Contains(doc.List, c) }
	for _, decl := range file.Decls {
		if decl.Pos() <= c.Pos() && c.Pos() < decl.End() && name == "assert" {
			return true
		}
		switch d := decl.(type) {
		case *ast.FuncDecl:
			switch {
			case d.Pos() <= c.Pos() && c.Pos() < d.End():
				return false
			case in(d.Doc):
				return !slices.Contains([]string{"assert", "invariant", "state"}, name)
			}
		case *ast.GenDecl:
			if d.Tok != token.TYPE {
				break
			}
			for _, spec := range d.Specs {
				if in(TypeDoc(d, spec.(*ast.TypeSpec))) {
					return slices.Contains([]string{"invariant", "lockorder", "state"}, name)
				}
			}
			if in(d.Doc) {
				// The doc of a group belongs to none of its types.
				return slices.Contains([]string{"lockorder", "state"}, name)
			}
		}
	}
	return name == "lockorder"
}

// TypeDoc returns the doc comment of the type that ts declares in gd. The
// doc comment of a parenthesized group belongs to none of its types.
func TypeDoc(gd *ast.GenDecl, ts *ast.TypeSpec) *ast.CommentGroup {
	if ts.Doc == nil && !gd.Lparen.IsValid() {
		return gd.Doc
	}
	return ts.Doc
}
