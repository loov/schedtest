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
	"assert": true, "ensures": true, "invariant": true, "lockorder": true, "requires": true, "snapshot": true,
}

// IsContract reports whether the directive called name is a contract, which
// only the interpreter checks.
func IsContract(name string) bool {
	switch name {
	case "assert", "ensures", "invariant", "lockorder", "requires", "snapshot":
		return true
	}
	return false
}

// Directive splits a //schedtest: comment into its name and arguments. Any
// white space may separate them.
func Directive(comment string) (name, args string, ok bool) {
	text, ok := strings.CutPrefix(comment, "//")
	if !ok {
		return "", "", false
	}
	return directive(text)
}

func directive(text string) (name, args string, ok bool) {
	rest, ok := strings.CutPrefix(text, "schedtest:")
	if !ok {
		return "", "", false
	}
	if i := strings.IndexAny(rest, " \t\r\n"); i >= 0 {
		return rest[:i], strings.TrimSpace(rest[i:]), true
	}
	return rest, "", true
}

// CheckDirectives rejects comments that look like a directive but that no
// tool would read, because of a misspelled name, extra slashes or a space
// after the slashes. Otherwise the check or actor they ask for would be missing
// without notice. With a space it can also be prose, so that is an error only
// where the directive would have an effect.
func CheckDirectives(fs *token.FileSet, file *ast.File) error {
	unknown := func(pos token.Pos, name string) error {
		return fmt.Errorf("%s: unknown directive //schedtest:%s, want one of %s",
			fs.Position(pos), name, strings.Join(slices.Sorted(maps.Keys(directives)), ", "))
	}
	for _, group := range file.Comments {
		for _, c := range group.List {
			if name, _, ok := Directive(c.Text); ok && !directives[name] {
				return unknown(c.Pos(), name)
			}
			if rest, ok := strings.CutPrefix(c.Text, "/*"); ok {
				// No tool reads a block comment, but a line of one can look
				// like a directive that checks something.
				rest = strings.TrimSuffix(rest, "*/")
				if name, _, ok := directive(rest); ok && !directives[name] {
					return unknown(c.Pos(), name)
				}
				for at := 0; at < len(rest); {
					line, _, _ := strings.Cut(rest[at:], "\n")
					text := strings.TrimLeft(line, " \t*")
					name, args, ok := directive(text)
					if !ok {
						at += len(line) + 1
						continue
					}
					// The arguments can go on after the line.
					_, all, _ := directive(rest[at+len(line)-len(text):])
					if at == 0 && text == line || directives[name] && (applies(file, c, name, args) || applies(file, c, name, all)) {
						pos := c.Pos()
						if at > 0 {
							// The scanner strips carriage returns from c.Text.
							start := fs.PositionFor(pos, false).Line + strings.Count(rest[:at], "\n")
							pos = fs.File(pos).LineStart(start) + token.Pos(len(line)-len(text))
						}
						return fmt.Errorf("%s: write //schedtest:%s as a line comment", fs.Position(pos), name)
					}
					at += len(line) + 1
				}
				continue
			}
			rest := strings.TrimPrefix(c.Text, "//")
			if more := strings.TrimLeft(rest, "/"); more != rest {
				// Prose never starts right after the slashes. A directive
				// commented out as "// //schedtest:" stays off.
				text := strings.TrimLeft(more, " \t")
				name, args, ok := directive(text)
				if ok && text == more && !directives[name] {
					return unknown(c.Pos(), name)
				}
				if ok && directives[name] && (text == more || applies(file, c, name, args)) {
					return fmt.Errorf("%s: write //schedtest:%s with two slashes", fs.Position(c.Pos()), name)
				}
				continue
			}
			if text := strings.TrimLeft(rest, " \t"); text != rest {
				if name, args, ok := directive(text); ok && directives[name] && applies(file, c, name, args) {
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
	actorArg  = regexp.MustCompile(`^` + ident + `(\.` + ident + `)?(\*\+?\d+|@\+?[\d.a-zµμ]+)?$`)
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
	case "snapshot":
		_, expr, ok := Snapshot(args)
		if !ok {
			return false
		}
		args = expr
	}
	// The others hold a contract.
	_, err := parser.ParseExpr(args)
	return err == nil
}

// Snapshot splits the arguments of a snapshot into its name and expression.
// It reports false when they do not have the form name = expression.
func Snapshot(args string) (name, expr string, ok bool) {
	name, expr, ok = strings.Cut(args, "=")
	name, expr = strings.TrimSpace(name), strings.TrimSpace(expr)
	return name, expr, ok && token.IsIdentifier(name) && expr != "" && expr[0] != '='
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
		if decl.Pos() <= c.Pos() && c.Pos() < decl.End() && (name == "assert" || name == "snapshot") {
			return true
		}
		switch d := decl.(type) {
		case *ast.FuncDecl:
			switch {
			case d.Pos() <= c.Pos() && c.Pos() < d.End():
				return false
			case in(d.Doc):
				return !slices.Contains([]string{"assert", "invariant", "snapshot", "state"}, name)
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
